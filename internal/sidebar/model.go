// The sidebar's bubbletea loop: Model/Update, messages, and building the
// plain row list from tmux.QuerySessions(). View() lives in view.go, and
// goroutine/signal startup lives in run.go — split by responsibility, same
// package.
package sidebar

import (
	"io"
	"os"
	"time"

	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"

	"tagent/internal/agents"
	"tagent/internal/metrics"
	"tagent/internal/scrape"
	"tagent/internal/tasks"
	"tagent/internal/tmux"
	"tagent/internal/workflow"
)

const (
	// refreshInterval is the cycle for rebuilding the list from tmux.QuerySessions().
	refreshInterval = 3 * time.Second
	// hiddenRefreshEvery: a hidden window refreshes once per this many ticks.
	hiddenRefreshEvery = 10
	// animInterval is the cycle for advancing the spinner frame, and also the
	// debounce cadence for writing global options (cursor/repo filter) that
	// changed locally.
	animInterval = 200 * time.Millisecond
	// footerHeight is the number of key-hint lines at the bottom of the pane
	// (renderKeyHints, view.go) — also drawn outside the viewport, for the same
	// reason as filterBarHeight.
	footerHeight = 1
)

// Model is the sidebar's TUI state.
type Model struct {
	focus          int // the focused card (cardAgents...cardWorkflows)
	workflowCursor int
	workflowDelete string
	agentsOpen     bool // the Agents card shows the Definitions tab (t)
	agents         []agents.Agent
	agentTierNow   map[string]string // tier -> the candidate it starts on now, from routing.yaml
	agentCursor    int
	agentDelete    string
	agentDetail    bool
	taskForm       string
	taskInput      string
	commentBox     bool // the Activity tab's inline composer is open; its text is taskInput
	commentPick    int  // highlighted @role suggestion
	taskStep       int
	newAgent       newAgentForm // the N form's fields (new_agent.go)
	promptPane     string       // target of the "send prompt" form (i)

	taskNotice string
	noticeSeen string        // the notice the timer below belongs to
	noticeAt   time.Time     // when it first showed
	noticeFor  time.Duration // how long it stays (@agent_notice_seconds)

	output io.Writer
	// dialogs: prompts of waiting agents by pane id (approval inbox).
	dialogs map[string]scrape.Dialog
	// standalone: running outside tmux (standalone.go), with no window of
	// its own; panels follow the selected agent instead.
	standalone bool
	// launchDir: standalone only, the repo root tagent was started in. It is
	// the board scope and new-agent dir for the whole session.
	launchDir string
	repoDir   string
	// helpOpen shows the shortcut list (`?`); helpScroll is its first line.
	helpAll    bool
	helpOpen   bool
	helpScroll int
	// dialogOpen: panes whose approval answers are shown.
	dialogOpen map[string]bool

	// avatar is the avatar config (avatar.go), refreshed with the theme.
	avatar AvatarConfig

	// windowID is the window this sidebar sits in (current-window header,
	// focus following); lastFocus is the agent pane last seen focused there.
	windowID  string
	lastFocus string
	// digestKicked is the agents' state this sidebar last asked a line for
	// (digestKick, digest.go).
	digestKicked   string
	digestKickedAt time.Time

	// notes/notesScope: the shared-context board of the project of the pane
	// under the cursor, shown below the list when there's room (view.go).
	notes             []tasks.Task
	attachments       []tasks.TicketAttachment // selected ticket only; refreshed by syncAttachments
	attachmentsKey    string
	notesScope        string
	dashboard         bool
	maximized         bool // the focused card fills the body (Z); esc or q restores
	metricState       metrics.State
	metricScope       string
	metricBusy        bool
	metricTick        int
	boardDrawer       bool                // the ticket detail takes the body (enter)
	boardWorkflows    []workflow.Workflow // listed under the board
	boardFlow         bool                // workflow view: the configured statuses and who acts in each
	boardConfigView   bool                // read-only board config summary (B)
	boardConfigScroll int
	detailScroll      int
	detailTab         int  // the ticket panel's tab: Details, Chat, Activity or Run
	detailDescOpen    bool // the drawer shows the whole description
	detailSysOpen     bool // the drawer shows the dispatch/system events
	chat              ticketChat
	chatBusy          bool // a chat read is in flight; do not start another
	boardDir          string
	flowWorkflow      string
	boardHistory      []tasks.Event
	boardConfig       tasks.BoardConfig
	taskCursor        int
	taskDelete        bool
	chartDays         int
	// The free-form pane layout (panegrid.go): the saved boxes per width class,
	// the boxes being edited (M), the selected pane, and the canvas scroll.
	layouts     layoutFile
	layoutEdit  bool
	layoutSel   string
	layoutDraft []paneBox
	layoutDirty bool      // enter saves only after a change, so an untouched layout stays auto-sized
	compact     bool      // @agent_compact: the stored layout is drawn packed and cannot be edited
	drag        *paneDrag // a mouse drag in progress (pane_layout.go)
	scrollX     int
	scrollY     int

	// tmuxPane is the sidebar pane's own $TMUX_PANE — for future operations
	// that need to distinguish "my own pane" (task 3, selecting a pane other
	// than itself).
	tmuxPane string

	// sessions is the most recent raw result of tmux.QuerySessions() — kept
	// around so changing the repo filter can rebuild rows IMMEDIATELY,
	// without waiting for the next 1s refresh tick (buildRows needs the
	// original Path, which is lost once flattened into rows).
	sessions []tmux.SessionInfo
	// repoNames: cache of allRepoNames, refreshed in applyRows.
	repoNames []string

	rows      []Row
	viewport  viewport.Model
	scroll    ScrollState
	width     int
	height    int
	animFrame int
	// animPaused is set while this sidebar's window is hidden: the 200ms tick
	// chain stops (no re-render for nobody to see) and resumes on focus.
	animPaused bool
	// hiddenTicks counts refresh ticks while the window is hidden.
	hiddenTicks int

	// cursor is the index of the currently selected pane row (headers
	// excluded) — see the "Cursor" comment above buildRows.
	cursor int
	// cursorDirty marks that the cursor has changed and has NOT YET been
	// SUCCESSFULLY written to @sidebar_cursor — a debounce mechanism: holding
	// down j/k continuously produces only ONE tmux write at the next
	// AnimTick. Only cleared when cursorSavedMsg reports success (see
	// cursorSavedMsg) — a failed write stays dirty and is retried next tick.
	// Ports the debounce+retry idea from state/global.rs.
	cursorDirty bool
	// cursorSaveInFlight is true while a saveCursorCmd is waiting for tmux to
	// respond — blocks the next AnimTick from firing another write on top of
	// it before knowing whether the previous one succeeded or failed.
	cursorSaveInFlight bool

	// repoFilter is the name of the repo currently being filtered, or
	// RepoFilterAll. Changed via the popup (Enter confirms the selection) —
	// debounced write to @sidebar_repo_filter exactly like cursor/filter.
	repoFilter             string
	repoFilterDirty        bool
	repoFilterSaveInFlight bool

	// popup is the "at most one popup open" state machine (popup.go).
	popup Popup

	theme Theme
	icons Icons

	// dirtyByPane is the cache of "most recent git fetch" keyed by pane id —
	// ONLY updated for the pane currently under the cursor (applyDetailMsg);
	// keyed by id so other panes' values stay at their "last known" state
	// when the cursor moves away, and are NOT cleared. Deliberately not a
	// background worker scanning every pane (see the comment on Row.Dirty
	// and workers.go) — this is why the Dirty badge can be stale/missing for
	// a pane the cursor has never visited in this session.
	dirtyByPane map[string]bool

	// portsByPane is the most recent result of the background port-scan
	// worker (workers.go, every 10 seconds), keyed by pane id — recomputed
	// every time a portScanMsg arrives (computePortsByPane, workers.go) from
	// the process snapshot + the current m.sessions.
	portsByPane map[string][]int
	// sessionNames is the most recent result of the background session-name
	// scan worker (workers.go, every 10 seconds), keyed by session id.
	sessionNames map[string]string

	// ─── Worktree-delete confirmation popup (drives worktree.Remove) ────
	removeConfirmOpen   bool
	removeConfirmPaneID string
	removeConfirmBranch string
	removeConfirmError  string
	// removeConfirmPaneIDs is set instead of removeConfirmPaneID/Branch when
	// the popup was opened from a multi-select bulk delete (the "v"/"x"
	// keys) — non-empty means "bulk mode", applying the chosen RemoveMode to
	// every id in this list instead of a single pane.
	removeConfirmPaneIDs []string

	// selectedPanes is the multi-select set (the "v" key) driving bulk
	// delete — process-memory only. Cleared whenever the bulk confirm popup
	// closes, by cancel or by confirm.
	selectedPanes map[string]bool

	// lastRemoved is the most recently removed worktree+branch (captured by
	// removeCmd right before deletion, detail.go), consumed by the "u" key
	// (undoRemoveCmd) — single-slot, process-memory only. A later removal
	// overwrites it; there is no undo history beyond the last one.
	lastRemoved *removedWorktree

	// aheadBehindByPane is the cache of "most recent git fetch" ahead/behind
	// badge keyed by pane id — same last-known/cursor-only trade-off as
	// dirtyByPane above.
	aheadBehindByPane map[string]string

	// pinnedPanes is the set of pane ids pinned to the top of the list (the
	// "p" key) — process-memory only, lost on sidebar restart. A pane that
	// disappears (agent exits) simply falls out of the next rebuilt row list;
	// its stale id staying in this set is harmless (never looked up again).
	pinnedPanes map[string]bool
	sizeOwners  map[string]bool
	webStatus   string // @agent_web_status: "⊕ :7777", empty when the web UI is off

	// filterQuery/filterEditing: the "/" text filter (name/agent/status
	// substring, case-insensitive). filterEditing is true while the user is
	// actively typing (all non-control keys are consumed as filter text);
	// pressing Enter or Esc while editing exits edit mode. Esc while NOT
	// editing clears the filter entirely. Process-memory only.
	filterQuery   string
	filterEditing bool
}

// NewModel builds the initial Model, with an empty list until the first
// RefreshMsg arrives. repoFilter defaults to "all" until repoFilterLoadedMsg
// arrives; theme/icons default until the first RefreshMsg loads from tmux
// (see refreshCmd).
func NewModel(tmuxPane string) Model {
	return Model{
		output:     os.Stdout,
		tmuxPane:   tmuxPane,
		viewport:   viewport.New(0, 0),
		repoFilter: RepoFilterAll,
		theme:      DefaultTheme(),
		icons:      DefaultIcons(),
		chartDays:  7,
		layouts:    loadLayouts(),
	}
}

// EnableDashboard uses the same responsive view in both sidebar and zoomed modes.
func (m *Model) EnableDashboard() { m.dashboard = true }

// Init fires the command to build the list for the first time, starts both
// tick loops, and reads @sidebar_cursor/@sidebar_repo_filter so state
// survives reopening the sidebar.
func (m Model) Init() tea.Cmd {
	return tea.Batch(
		refreshCmd(), tickRefreshCmd(), tickAnimCmd(),
		loadCursorCmd(), loadRepoFilterCmd(),
		func() tea.Msg { return boardLoadMsg{} },
	)
}

// avatarH is the height the avatar takes at the top (0 when off).
func (m Model) avatarH() int {
	switch {
	case !m.avatar.enabled():
		return 0
	case m.height >= m.tallHeight()+avatarListMin:
		return m.tallHeight()
	}
	return avatarHeight
}

// resizeViewport gives the list what's left under the avatar and above the
// key-hint line.
func (m *Model) resizeViewport() {
	m.viewport.Width = m.width
	if m.horizontal() {
		m.viewport.Width = m.width / 3
	}
	m.viewport.Height = max(0, m.height-footerHeight-m.listTop())
	m.syncViewport()
}

func (m Model) horizontal() bool { return m.width >= 90 && m.width > 2*m.height }

func (m Model) avatarWidth() int {
	if m.horizontal() {
		return m.width / 3
	}
	return m.width
}

func (m Model) listTop() int {
	if m.horizontal() {
		return 0
	}
	return m.avatarH()
}
