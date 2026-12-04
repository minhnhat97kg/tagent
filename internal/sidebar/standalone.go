package sidebar

import (
	"os"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"tagent/internal/tasks"
	"tagent/internal/tmux"
)

// Standalone mode: tagent run in a plain terminal (no $TMUX) shows the
// dashboard on the left and the live screen of the selected agent's pane on
// the right. Enter focuses the pane (keys go to the agent), ctrl+] returns.

// Any of these returns from the agent to the list (ctrl+] alone did not reach
// some terminals/keyboards); a click on the list works too.
func isLeaveKey(s string) bool { return s == "ctrl+]" || s == "ctrl+\\" || s == "ctrl+^" }

type standaloneModel struct {
	left       Model
	w, h       int
	focusRight bool
	paneID     string // pane shown on the right
	shell      string // fallback shell pane
	shellAsked bool
	screen     string // its last capture
	prepared   string // pane whose window was last resized/zoomed
	preparedW  int
	preparedH  int
	capturing  bool
	cx, cy     int      // the agent's cursor, in screen cells
	cursorOn   bool     // and whether it is visible
	layout     int      // layoutSplit…
	leftW      int      // split: the list's width the user set (0 = default); saved in layout.json
	sepDrag    bool     // a mouse drag of the separator is in progress
	leftView   string   // rendered dashboard, reused across screen polls
	borrowed   string   // window of the user's own session we resized
	idlePanes  []string // idle shells seen by the last cleanup sweep
}

type shellMsg struct{ id string }

// newStandaloneModel is the dashboard for a standalone run, scoped to the repo
// it was started in (not the cursor's pane, which may be in $HOME).
func newStandaloneModel() Model {
	left := NewModel("")
	left.EnableDashboard()
	left.standalone = true
	cwd, _ := os.Getwd()
	left.launchDir = tasks.MainRoot(cwd)
	return left
}

func runStandalone() int {
	left := newStandaloneModel()
	m := standaloneModel{left: left, leftW: loadLayouts().Left}
	p := tea.NewProgram(m, tea.WithAltScreen(), tea.WithMouseCellMotion())
	done := make(chan struct{})
	startBackgroundWorkers(p, done)
	final, err := p.Run()
	close(done)
	if sm, ok := final.(standaloneModel); ok {
		restoreWindow(sm.borrowed)
	}
	if err != nil {
		return 1
	}
	return 0
}

// Layouts, cycled with z. In the split the list's width is set with < > or by
// dragging the separator, and kept in layout.json.
const (
	layoutSplit     = iota // dashboard ~1/3, agent the rest
	layoutHalf             // half and half
	layoutAgent            // the agent alone
	layoutDashboard        // the dashboard alone
	layoutCount
)

var layoutNames = [layoutCount]string{"split", "half", "agent", "dashboard"}

const (
	minPaneW  = 20 // the narrowest list or agent the user can make
	leftStepW = 4  // columns per < or >
)

func (m standaloneModel) leftWidth() int {
	switch m.layout {
	case layoutHalf:
		return m.w / 2
	case layoutAgent:
		return 0
	case layoutDashboard:
		return m.w
	}
	if m.leftW > 0 && m.w >= 2*minPaneW {
		return min(max(m.leftW, minPaneW), m.w-minPaneW)
	}
	return min(48, max(36, m.w/3))
}

// rightX is the first column of the agent's screen.
func (m standaloneModel) rightX() int {
	if lw := m.leftWidth(); lw > 0 {
		return lw + 1
	}
	return 0
}

// listKeys: the dashboard's agent list has the keys (not a form, the board,
// the help or another panel), so Enter/N/z are ours to take.
func (m standaloneModel) listKeys() bool {
	l := m.left
	return l.focus == cardAgents && !l.boardDrawer && !l.boardFlow && !l.helpOpen && l.taskForm == "" && !l.layoutEdit
}

// rightSize is the area inside the agent's frame: the frame takes 2 columns and
// 3 rows (top border with the title, bottom border, and the hint line under it).
func (m standaloneModel) rightSize() (int, int) {
	return max(0, m.w-m.rightX()-2), max(3, m.h-3)
}

func (m standaloneModel) Init() tea.Cmd {
	return tea.Batch(m.left.Init(), shotTick(false), cleanupTick())
}

func (m standaloneModel) selected() string {
	id, _ := paneIDAt(m.left.rows, m.left.cursor)
	return id
}

// Update re-renders the dashboard only when a message could have changed it:
// screen polls arrive many times a second and leave it alone.
func (m standaloneModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	next, cmd := m.update(msg)
	sm := next.(standaloneModel)
	switch msg.(type) {
	case shotTickMsg, shotNowMsg, paneShotMsg:
		if sm.leftView != "" {
			return sm, cmd
		}
	}
	sm.leftView = lipgloss.NewStyle().Width(max(1, sm.leftWidth())).Height(sm.h).MaxHeight(sm.h).Render(sm.left.View())
	return sm, cmd
}

func (m standaloneModel) update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.w, m.h = msg.Width, msg.Height
		updated, cmd := m.left.Update(tea.WindowSizeMsg{Width: max(1, m.leftWidth()), Height: msg.Height})
		m.left = updated.(Model)
		return m.follow(cmd)

	case shotTickMsg:
		if m.capturing || m.paneID == "" {
			return m, shotTick(m.focusRight)
		}
		m.capturing = true
		return m, tea.Batch(shotTick(m.focusRight), capture(m.paneID))

	case cleanupTickMsg:
		return m, tea.Batch(cleanupTick(), sweepIdlePanes(m.idlePanes, []string{m.paneID, m.shell}))

	case cleanupMsg:
		m.idlePanes = msg.idle
		return m, nil

	case shotNowMsg: // right after a key: show the echo without waiting a tick
		if m.capturing || m.paneID == "" {
			return m, nil
		}
		m.capturing = true
		return m, capture(m.paneID)

	case fittedMsg:
		m.borrowed = msg.borrowed
		return m, nil

	case shellMsg:
		m.shell = msg.id
		return m.follow(nil)

	case paneShotMsg:
		m.capturing = false
		if msg.id == m.shell && msg.text == "" && tmux.DisplayMessage(msg.id, "#{pane_id}") == "" {
			m.shell, m.shellAsked = "", false
			return m.follow(nil)
		}
		if msg.id == m.paneID {
			m.screen, m.cx, m.cy, m.cursorOn = msg.text, msg.cx, msg.cy, msg.cursorOn
		}
		return m, nil

	case tea.KeyMsg:
		if m.focusRight {
			if isLeaveKey(msg.String()) {
				m.focusRight = false
				return m, nil
			}
			return m, tea.Batch(forwardKey(m.paneID, msg),
				tea.Tick(25*time.Millisecond, func(time.Time) tea.Msg { return shotNowMsg{} }))
		}
		if !m.listKeys() {
			break
		}
		switch msg.String() {
		case "enter":
			// A pending approval keeps its own Enter (reveal the answers).
			if _, pending := m.left.dialogs[m.selected()]; (!pending || m.left.dialogOpen[m.selected()]) && !m.left.agentsOpen { // the Definitions tab takes Enter for its detail
				if m.paneID != "" {
					if m.layout == layoutDashboard {
						m.layout = layoutSplit
						return m.relayout()
					}
					m.focusRight = true
					return m, nil
				}
			}
		case "N":
			m.left.taskForm, m.left.taskInput, m.left.taskNotice = "new-agent", "", ""
			m.left.newAgent = newAgentForm{harness: m.left.defaultNewAgentHarness(), roles: m.left.newAgentRoles()}
			return m, nil
		case "z":
			m.layout = (m.layout + 1) % layoutCount
			return m.relayout()
		case "<", ">", "=":
			if m.layout != layoutSplit {
				break
			}
			switch msg.String() {
			case "<":
				m.leftW = m.leftWidth() - leftStepW
			case ">":
				m.leftW = m.leftWidth() + leftStepW
			default:
				m.leftW = 0
			}
			_ = saveLeftWidth(m.leftW) // a failed save only loses the width at the next start
			return m.relayout()
		}

	case tea.MouseMsg:
		if msg.Action == tea.MouseActionPress && m.left.drag != nil { // a press anywhere ends a drag whose release was lost
			m.left = m.left.cancelDrag()
		}
		if msg.Action == tea.MouseActionPress && m.sepDrag { // likewise a separator drag whose release was lost
			m.sepDrag = false
			_ = saveLeftWidth(m.leftW)
		}
		if m.sepDrag || m.layout == layoutSplit && msg.Button == tea.MouseButtonLeft && msg.Action == tea.MouseActionPress && msg.X == m.leftWidth() {
			switch msg.Action {
			case tea.MouseActionPress:
				m.sepDrag = true
			case tea.MouseActionMotion:
				m.leftW = max(msg.X, minPaneW) // 0 would mean the default
				return m.relayout()
			case tea.MouseActionRelease:
				m.sepDrag = false
				_ = saveLeftWidth(m.leftW)
			}
			return m, nil
		}
		dragging := m.left.drag != nil && msg.Action != tea.MouseActionPress // a drag may cross into the right pane or the separator
		if !dragging && m.layout != layoutDashboard && msg.X >= m.rightX() && msg.Y >= 0 {
			if msg.Button == tea.MouseButtonLeft && msg.Action == tea.MouseActionPress && m.paneID != "" {
				m.focusRight = true
			}
			if m.focusRight {
				rw, rh := m.rightSize()
				if x, y := msg.X-m.rightX()-1, msg.Y-1; x >= 0 && x < rw && y >= 0 && y < rh { // inside the frame
					forwardMouse(m.paneID, msg, x, y)
				}
			}
			return m, nil
		}
		if !dragging && (m.layout == layoutAgent || msg.X == m.leftWidth()) { // the separator (or no list shown)
			return m, nil
		}
		if msg.Button == tea.MouseButtonLeft && msg.Action == tea.MouseActionPress {
			m.focusRight = false // clicking the list leaves the agent
		}
	}
	updated, cmd := m.left.Update(msg)
	m.left = updated.(Model)
	if _, ok := msg.(RefreshMsg); ok && m.selected() == "" && m.shell == "" && !m.shellAsked {
		m.shellAsked = true
		cwd, _ := os.Getwd()
		cmd = tea.Batch(cmd, openShell(cwd))
	}
	return m.follow(cmd)
}

// relayout resizes the dashboard and the agent's pane to the current layout.
func (m standaloneModel) relayout() (tea.Model, tea.Cmd) {
	m.leftView = ""
	updated, cmd := m.left.Update(tea.WindowSizeMsg{Width: max(1, m.leftWidth()), Height: m.h})
	m.left = updated.(Model)
	m.prepared = "" // refit the pane
	return m.follow(cmd)
}

// follow keeps the right side on the selected pane, preparing its window.
func (m standaloneModel) follow(cmd tea.Cmd) (tea.Model, tea.Cmd) {
	id := m.selected()
	if id == "" {
		id = m.shell
	}
	w, h := m.rightSize()
	if id == m.paneID && id == m.prepared && w == m.preparedW && h == m.preparedH {
		return m, cmd
	}
	if id != m.paneID {
		m.screen = ""
	}
	m.paneID, m.prepared, m.preparedW, m.preparedH = id, id, w, h
	prev := m.borrowed
	m.borrowed = ""
	return m, tea.Batch(cmd, func() tea.Msg {
		restoreWindow(prev)
		return fitPane(id, w, h)
	})
}
