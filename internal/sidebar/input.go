package sidebar

import (
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"tagent/internal/tasks"
	"tagent/internal/worktree"
)

// quickAction acts on the most urgent alert (avatar.go: Act) — space, or a
// click on the avatar.
func (m Model) quickAction() (tea.Model, tea.Cmd) {
	alerts := Alerts(m.sessions) // same alerts as the avatar shows
	if len(alerts) == 0 {
		return m, nil
	}
	a, cfg, from := alerts[0], m.avatar, m.tmuxPane
	return m, func() tea.Msg {
		Act(a, cfg, from)
		return refreshRequestMsg{}
	}
}

// boardTaskAt maps a click on a visible board row to its task.
func (m Model) boardTaskAt(x, y int) (tasks.Task, bool) {
	if len(m.notes) == 0 || m.notesScope == "" {
		return tasks.Task{}, false
	}
	free, firstY := 0, 0
	if m.horizontal() {
		left, middle := m.width/3, m.width/3
		if x < left+middle || x >= m.width {
			return tasks.Task{}, false
		}
		free, firstY = m.height-footerHeight, 2
	} else {
		if x < 0 || x >= m.viewport.Width {
			return tasks.Task{}, false
		}
		free = m.viewport.Height - len(m.rows)
		if free < contextMinLines {
			return tasks.Task{}, false
		}
		lines := m.contextLines(m.viewport.Width)
		firstY = m.listTop() + m.viewport.Height - len(lines) + 2
	}
	visible := m.visibleBoardTasks(free)
	idx := y - firstY
	if idx < 0 || idx >= len(visible) {
		return tasks.Task{}, false
	}
	return visible[idx], true
}

// handleMouse: a click on the expand button (start of the bottom line)
// behaves like the o key; a click on a pane row selects it; the wheel moves
// the cursor like j/k. Everything else is ignored.
func (m Model) handleMouse(msg tea.MouseMsg) (tea.Model, tea.Cmd) {
	if m.drag != nil { // a drag owns the mouse until its release
		switch {
		case msg.Action == tea.MouseActionRelease:
			return m.endDrag(), nil
		case msg.Action == tea.MouseActionMotion:
			if m.dragOK() {
				return m.dragTo(msg.X, msg.Y), nil
			}
			return m, nil
		case msg.Button == tea.MouseButtonLeft && msg.Action == tea.MouseActionPress:
			m = m.cancelDrag() // the release was lost: this press starts over
		}
	}
	if m.dashboard && (m.subView() || m.taskForm != "" || m.helpOpen) {
		if m.subView() && m.taskForm == "" && !m.helpOpen && !m.taskDelete { // a sub-view takes the wheel as j/k and no clicks
			if msg.Button == tea.MouseButtonWheelDown {
				return m.handleKey(tea.KeyMsg{Type: tea.KeyDown})
			}
			if msg.Button == tea.MouseButtonWheelUp {
				return m.handleKey(tea.KeyMsg{Type: tea.KeyUp})
			}
		}
		return m, nil // Dashboard hit targets are not valid while an overlay replaces it.
	}
	if m.dashboard {
		g := m.dashGeometry()
		sx, sy := g.clampScroll(m.scrollX, m.scrollY)
		inBody := msg.Y >= 1 && msg.Y < m.height-1 // top bar and footer are not canvas rows
		if inBody {                                // body rows are canvas rows: undo the scroll once, for every hit test below
			msg.X, msg.Y = msg.X+sx, msg.Y+sy
		}
		if inBody && (msg.Button == tea.MouseButtonWheelUp || msg.Button == tea.MouseButtonWheelDown) {
			if m.layoutEdit || !g.interior(msg.X, msg.Y) { // over empty canvas or a border: scroll the canvas
				return m.scrollCanvas(g, map[bool]int{true: 3, false: -3}[msg.Button == tea.MouseButtonWheelDown]), nil
			}
		}
		if m.layoutEdit { // clicks do nothing while a layout is being edited
			return m, nil
		}
		if inBody && !m.compact && !m.taskDelete && msg.Button == tea.MouseButtonLeft && msg.Action == tea.MouseActionPress {
			m = m.startDrag(g, msg.X, msg.Y) // the click below still runs; the boxes are taken before it changes focus
		}
	}
	if m.dashboard && msg.Button == tea.MouseButtonLeft && msg.Action == tea.MouseActionPress {
		g := m.dashGeometry()
		// A click on an unfocused card only focuses it (it grows under the pointer);
		// on the focused card it selects the row, lane tab or ticket.
		focusCard := func(f int) Model {
			m.focus = f
			return m
		}
		switch {
		case g.agents.contains(msg.X, msg.Y):
			wasFocused := m.focus == cardAgents
			m = focusCard(0)
			if msg.Y == g.agents.y { // the tab titles: Running, Definitions
				_, spans := m.tabStrip([]string{"Running", "Definitions"}, b2i(m.agentsOpen), 3)
				for i, sp := range spans {
					if x := msg.X - g.agents.x; x >= sp.x0 && x < sp.x1 {
						m.agentsOpen, m.agentDetail = i == 1, false
						if m.agentsOpen {
							m = m.loadAgents()
						}
					}
				}
			} else if m.agentsOpen && wasFocused && msg.Y < g.agents.y+g.agents.h-1 { // a definition row
				start := max(0, m.agentCursor-max(1, g.agents.h-2)+1)
				if idx := start + msg.Y - g.agents.y - 1; idx < len(m.agents) {
					m.agentCursor = idx
				}
			}
			return m, nil
		case g.usage.contains(msg.X, msg.Y):
			return focusCard(3), nil
		case g.tasks.contains(msg.X, msg.Y):
			wasFocused := m.focus == cardTasks
			m = focusCard(2)
			var card bool
			m, card = m.tasksCardClick(msg.X-g.tasks.x, msg.Y-g.tasks.y, g.tasks.w, g.tasks.h, paneNum(2))
			if card && wasFocused {
				m, cmd, _ := m.boardKey("enter") // the ticket detail opens over the card
				return m, cmd
			}
			return m, nil
		case g.wf.contains(msg.X, msg.Y):
			wasFocused := m.focus == cardWorkflows
			m = focusCard(4)
			if listW, flowW := m.workflowCols(g.wf.w); wasFocused && msg.Y > g.wf.y && msg.Y < g.wf.y+g.wf.h-1 && (flowW == 0 || msg.X-g.wf.x < 2+listW) {
				start := max(0, m.workflowCursor-max(1, g.wf.h-2)+1)
				if idx := start + msg.Y - g.wf.y - 1; idx < len(m.boardWorkflows) {
					m.workflowCursor = idx
				}
			}
			return m, nil
		}
	}

	if msg.Button == tea.MouseButtonLeft && msg.Action == tea.MouseActionPress && m.tmuxPane != "" && !m.popup.IsRepoOpen() && !m.removeConfirmOpen {
		if task, ok := m.boardTaskAt(msg.X, msg.Y); ok {
			pane, scope, id := m.tmuxPane, m.notesScope, task.ID
			return m, func() tea.Msg { OpenBoardTask(pane, scope, id); return nil }
		}
	}
	if m.dashboard && (msg.Button == tea.MouseButtonWheelDown || msg.Button == tea.MouseButtonWheelUp) {
		// The wheel scrolls the task list when the pointer is over it.
		down := msg.Button == tea.MouseButtonWheelDown
		step := -1
		if down {
			step = 1
		}
		if g := m.dashGeometry(); g.agents.contains(msg.X, msg.Y) && m.agentsOpen {
			m.agentCursor = max(0, min(len(m.agents)-1, m.agentCursor+step))
			return m, nil
		} else if g.wf.contains(msg.X, msg.Y) {
			m.workflowCursor = max(0, min(len(m.boardWorkflows)-1, m.workflowCursor+step))
			return m, nil
		} else if g.tasks.contains(msg.X, msg.Y) {
			return m.laneStep(step), nil
		}
	}
	switch {
	case msg.Button == tea.MouseButtonWheelDown:
		return m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("j")})
	case msg.Button == tea.MouseButtonWheelUp:
		return m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("k")})
	case msg.Button != tea.MouseButtonLeft || msg.Action != tea.MouseActionPress:
		return m, nil
	case msg.Y == m.height-1 && msg.X < lipgloss.Width(expandButton):
		return m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("o")})
	case m.horizontal() && msg.Y < m.height-footerHeight && msg.X < m.avatarWidth() && m.avatar.enabled():
		return m.quickAction()
	case !m.horizontal() && msg.Y < m.avatarH():
		return m.quickAction()
	case msg.Y >= m.listTop() && msg.Y-m.listTop() < m.viewport.Height && (!m.horizontal() || (msg.X >= m.avatarWidth() && msg.X < m.avatarWidth()+m.viewport.Width)) && !m.popup.IsRepoOpen() && !m.removeConfirmOpen:
		// Row under the click → its index among selectable pane rows.
		line := m.viewport.YOffset + msg.Y - m.listTop()
		if line >= len(m.rows) || !isSelectablePaneRow(m.rows[line]) {
			return m, nil
		}
		idx := 0
		for _, r := range m.rows[:line] {
			if isSelectablePaneRow(r) {
				idx++
			}
		}
		if idx != m.cursor {
			m.cursor = idx
			m.cursorDirty = true
			m.syncViewport()
			if _, ok := paneIDAt(m.rows, m.cursor); ok {
				return m, m.detailRefreshCmd()
			}
		}
	}
	return m, nil
}

// handleKey handles a key. While a popup is open, navigation keys belong to
// the popup (clamped at the edges, no wraparound — popup.go); the "r" key
// that opens the popup only works when the popup is CLOSED, like the
// reference implementation (app/input.rs: the is_repo_popup_open() branch
// fully blocks the regular key branch below it).
func (m Model) handleKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if m.helpOpen {
		switch msg.String() {
		case "a":
			m.helpAll, m.helpScroll = true, 0
		case "j", "down":
			m.helpScroll++
		case "k", "up":
			m.helpScroll = max(0, m.helpScroll-1)
		default:
			m.helpOpen, m.helpScroll, m.helpAll = false, 0, false
		}
		return m, nil
	}
	if msg.String() == "?" && !m.popup.IsRepoOpen() && !m.removeConfirmOpen && !m.filterEditing {
		m.helpOpen, m.helpAll, m.helpScroll = true, false, 0
		return m, nil
	}
	if m.commentBox {
		return m.handleCommentBox(msg)
	}
	if m.taskForm != "" {
		return m.handleTaskForm(msg)
	}
	if m.dashboard && m.taskDelete {
		switch msg.String() {
		case "y":
			if m.taskCursor < len(m.notes) {
				scope, id := m.notesScope, m.notes[m.taskCursor].ID
				m.taskDelete = false
				return m, func() tea.Msg { err := tasks.Remove(scope, id); return actionResult("Task deleted", err) }
			}
		case "n", "esc":
			m.taskDelete = false
		}
		return m, nil
	}
	if m.removeConfirmOpen {
		return m.handleRemoveConfirmKey(msg)
	}
	if m.popup.IsRepoOpen() {
		return m.handlePopupKey(msg)
	}
	if m.filterEditing {
		return m.handleFilterKey(msg)
	}

	key := msg.String()
	if m.maximized && !m.subView() && m.workflowDelete == "" && m.agentDelete == "" && (key == "esc" || key == "q") { // restore: the card goes back to its place
		m.maximized = false
		return m.followPane(cardIDs[m.focus]), nil
	}
	next, cmd, ok := panes[m.focused()].Key(m, key)
	if !ok {
		next, cmd, _ = m.globalKey(key)
	}
	return next, cmd
}

// handleFilterKey handles keys while the "/" text filter is being edited —
// Esc cancels and clears the filter, Enter keeps it and stops editing
// (navigation keys work normally again), Backspace removes the last rune,
// any other printable rune is appended. Runs buildRows again on every
// change so the list narrows live as the user types.
func (m Model) handleFilterKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "esc":
		m.filterEditing = false
		m.filterQuery = ""
		m.applyRows()
		return m, nil

	case "enter":
		m.filterEditing = false
		return m, nil

	case "backspace":
		if m.filterQuery != "" {
			r := []rune(m.filterQuery)
			m.filterQuery = string(r[:len(r)-1])
			m.applyRows()
		}
		return m, nil
	}
	if msg.Type == tea.KeyRunes {
		m.filterQuery += string(msg.Runes)
		m.applyRows()
	}
	return m, nil
}

// handleRemoveConfirmKey handles keys while the worktree-delete confirmation
// popup is open — ported from the reference implementation's
// is_remove_confirm_open() branch in app/input.rs: Esc/n closes without
// changing anything, c deletes ONLY the window (keeps worktree+branch),
// Enter/y deletes both the window and the worktree+branch.
func (m Model) handleRemoveConfirmKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "esc", "n":
		m.removeConfirmOpen = false
		m.removeConfirmError = ""
		m.removeConfirmPaneIDs = nil
		m.selectedPanes = nil
		m.syncViewport()
		return m, nil

	case "c":
		return m, m.removeConfirmCmd(worktree.RemoveWindowOnly)

	case "enter", "y":
		return m, m.removeConfirmCmd(worktree.RemoveWindowAndWorktree)
	}
	return m, nil
}

// handlePopupKey handles keys while the repo popup is open — ported from the
// is_repo_popup_open() branch in app/input.rs: j/k (clamped at the edges, NO
// wraparound, quite unlike the status filter's left/right — verified
// against the reference implementation), Enter confirms, Esc closes without
// changing anything.
func (m Model) handlePopupKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	repos := m.allRepoNames()
	switch msg.String() {
	case "esc":
		m.popup.CloseRepo()
		m.syncViewport()
		return m, nil

	case "j", "down":
		m.popup.RepoNavDown(len(RepoNames(repos)))
		m.syncViewport()
		return m, nil

	case "k", "up":
		m.popup.RepoNavUp()
		m.syncViewport()
		return m, nil

	case "enter":
		if filter, ok := m.popup.ConfirmRepo(repos); ok {
			m.repoFilter = filter
			m.repoFilterDirty = true
			m.applyRows()
			return m, nil
		}
		m.syncViewport()
		return m, nil
	}
	return m, nil
}
