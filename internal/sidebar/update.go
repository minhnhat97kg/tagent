package sidebar

import (
	"fmt"
	"os"
	"strconv"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"tagent/internal/tasks"
	"tagent/internal/tmux"
	"tagent/internal/workflow"
)

// applyRows rebuilds rows from m.sessions + the current repoFilter, clamps
// the cursor, and loads the viewport content — used in every branch that
// changes either of those two things (RefreshMsg, repo filter change, popup
// confirmation).
func (m *Model) applyRows() {
	m.recomputeRepoNames()
	extras := rowExtras{
		Ports:         m.portsByPane,
		SessionNames:  m.sessionNames,
		Dirty:         m.dirtyByPane,
		AheadBehind:   m.aheadBehindByPane,
		Pinned:        m.pinnedPanes,
		Selected:      m.selectedPanes,
		FilterQuery:   m.filterQuery,
		CurrentWindow: m.windowID,
		Dialogs:       m.dialogs,
		DialogOpen:    m.dialogOpen,
	}
	// The cursor follows its pane, not its index: a pane added, removed or
	// regrouped above it would otherwise move the highlight to another one.
	prev, hadPrev := paneIDAt(m.rows, m.cursor)
	m.rows = buildRows(m.sessions, m.repoFilter, extras)
	for i := range m.rows {
		m.rows[i].SizedByWeb = m.sizeOwners[m.rows[i].PaneID]
	}
	if dir := m.focusDir(prev); dir != "" {
		harness, _ := tmux.GetOption(tmux.AgentOption)
		m.rows = append(m.rows, repoAgentRows(dir, harness)...)
	}
	if idx, ok := paneIndexOf(m.rows, prev); hadPrev && ok {
		m.cursor = idx
	}
	m.cursor = clampCursor(m.cursor, paneRowCount(m.rows))
	m.syncViewport()
}

// syncViewport rebuilds the viewport content from the current rows/cursor,
// scrolling to the cursor (scroll.go — pays off debt 3a Minor 3), then
// applies that offset to viewport.YOffset. While the repo popup is open, the
// viewport content is the popup list (view.go), not scrolled to the pane
// cursor.
func (m *Model) syncViewport() {
	if m.removeConfirmOpen {
		// The worktree-delete confirmation popup REPLACES the viewport
		// content, the same way the repo-selection popup below does — the
		// sidebar has no layered compositing. Bulk mode (removeConfirmPaneIDs
		// non-empty) reuses the exact same popup, just with a synthetic
		// "N worktrees" title instead of one branch name — no view.go change
		// needed.
		paneID, branch := m.removeConfirmPaneID, m.removeConfirmBranch
		if n := len(m.removeConfirmPaneIDs); n > 0 {
			paneID, branch = "", fmt.Sprintf("%d worktrees", n)
		}
		m.viewport.SetContent(renderRemoveConfirmPopup(paneID, branch, m.removeConfirmError, m.viewport.Width, m.theme))
		m.viewport.SetYOffset(0)
		return
	}

	if m.popup.IsRepoOpen() {
		names := RepoNames(m.allRepoNames())
		selected := m.popup.RepoSelected()
		m.viewport.SetContent(renderRepoPopup(names, selected, m.viewport.Width, m.theme))

		// Important 2 (final review 3b): previously SetContent did not reset
		// YOffset, so the popup was drawn from whatever offset was left over
		// from the pane list (e.g. after scrolling to the bottom) — losing
		// both the title line and the selected line, with no key to recover
		// since the popup has no manual scroll-up. Build a NEW ScrollState
		// matching the popup content (line 0 is the repoPopupTitle title,
		// the selected line is at selected+1) then EnsureVisible — this both
		// fixes the stale-offset overflow and auto-scrolls correctly if the
		// repo list is longer than the pane height.
		m.scroll = ScrollState{}
		m.scroll.EnsureVisible(selected+1, len(names)+1, m.viewport.Height)
		m.viewport.SetYOffset(m.scroll.Offset)
		return
	}

	m.viewport.SetContent(renderRowsAt(m.rows, m.viewport.Width, m.cursor, m.theme, m.icons, m.animFrame/2))
	if idx, ok := rowIndexOfCursor(m.rows, m.cursor); ok {
		m.scroll.EnsureVisible(idx, len(m.rows), m.viewport.Height)
		m.viewport.SetYOffset(m.scroll.Offset)
	}
}

// windowHidden reports whether this sidebar's tmux window is not the active
// window of an attached session. A window missing from m.sessions counts as
// visible, so an unknown state never freezes the animation.
func (m Model) windowHidden() bool {
	if m.standalone || m.windowID == "" {
		return false
	}
	for _, s := range m.sessions {
		for _, w := range s.Windows {
			if w.WindowID == m.windowID {
				return !(s.Attached && w.WindowActive)
			}
		}
	}
	return false
}

// resumeAnim restarts the paused animation tick once the window is visible
// again. It is called from refresh messages (every few seconds) and from
// SIGUSR1 refresh requests; the first render after the switch happens with
// whichever message arrives.
func (m *Model) resumeAnim() tea.Cmd {
	if !m.animPaused || m.windowHidden() {
		return nil
	}
	m.animPaused = false
	return tickAnimCmd()
}

// applyDetailMsg applies the detailFetchCmd result to Model — ignored if the
// cursor has already moved to a different pane before this Cmd returns
// (stale result; the next detailRefreshCmd round/periodic tick will re-ask for the
// correct current pane).
// focusDir is the repo the definitions list follows: a pane of the sidebar's
// own window (so other sessions do not change it); outside tmux (standalone)
// the selected agent's directory, else where tagent was started.
func (m Model) focusDir(selected string) string {
	if m.standalone && m.launchDir != "" {
		return m.launchDir
	}
	for _, s := range m.sessions {
		for _, w := range s.Windows {
			for _, p := range w.Panes {
				if p.Path == "" || p.PaneID == m.tmuxPane {
					continue
				}
				if !m.standalone && m.windowID != "" && w.WindowID == m.windowID || m.standalone && p.PaneID == selected {
					return p.Path
				}
			}
		}
	}
	if m.standalone {
		dir, _ := os.Getwd()
		return dir
	}
	return ""
}

func (m *Model) applyDetailMsg(msg detailMsg) {
	cursorID, ok := paneIDAt(m.rows, m.cursor)
	if msg.PaneID == "" || !ok || msg.PaneID != cursorID {
		return
	}
	if m.dirtyByPane == nil {
		m.dirtyByPane = map[string]bool{}
	}
	m.dirtyByPane[msg.PaneID] = msg.GitData.ChangedFileCount() > 0
	if m.aheadBehindByPane == nil {
		m.aheadBehindByPane = map[string]string{}
	}
	m.aheadBehindByPane[msg.PaneID] = aheadBehindLabel(msg.GitData.AheadBehind)
	if m.notesScope != msg.Scope || m.repoDir != msg.Dir {
		m.boardDir = ""
	}
	m.setNotes(msg.Notes)
	m.notesScope = msg.Scope
	m.repoDir = msg.Dir
	if m.dashboard && m.boardDir == "" {
		*m = m.boardContext() // board config and workflows load with the data, not on first Tab
	}
}

// allRepoNames returns the names of EVERY repo that currently has an agent
// pane, WITHOUT applying the status filter/repo filter — this is the list
// the repo-selection popup must see (matches repo_names() in the reference
// implementation, filter.rs:131-137: iterates state.repo_groups, i.e. the
// raw groups before filtering, not the already-filtered display rows). If
// repo names were derived from m.rows (already filtered), a repo whose
// panes are all hidden by the status filter would disappear from the popup
// entirely — incorrect relative to the reference implementation's behavior.
// Returns the cached version, recomputed in applyRows (the only place
// m.sessions changes). This function used to call GroupPanesByRepo — i.e.
// os.Lstat/os.ReadFile probing for .git for every pane — directly inside
// Update; while the repo popup is open, every j/k press ran it twice
// (handlePopupKey + syncViewport), so I/O scaled with keystroke rate.
func (m *Model) allRepoNames() []string {
	return m.repoNames
}

func (m *Model) recomputeRepoNames() {
	groups := GroupPanesByRepo(m.sessions)
	names := make([]string, 0, len(groups))
	for _, g := range groups {
		names = append(names, g.Name)
	}
	m.repoNames = names
}

// Update handles a message. No branch calls tmux.QuerySessions() directly —
// it always goes through refreshCmd() so the subprocess call stays inside a
// tea.Cmd.
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if _, ok := msg.(taskActionMsg); ok {
		m.attachmentsKey = ""
		m.chat = ticketChat{} // a comment or a status move changes what the chat shows
	}
	next, cmd := m.update(msg)
	if nm, ok := next.(Model); ok {
		nm = nm.syncAttachments().expireNotice()
		// The Chat tab follows the ticket under the cursor and the pane transcript
		// without the keys having to ask for it.
		var chatCmd tea.Cmd
		if nm, chatCmd = nm.chatLoadCmd(); chatCmd != nil {
			cmd = tea.Batch(cmd, chatCmd)
		}
		return nm, cmd
	}
	return next, cmd
}

// expireNotice clears taskNotice once it has been up for @agent_notice_seconds
// (default 10). A new notice starts its own clock; the option is read then, not
// on every update.
func (m Model) expireNotice() Model {
	if m.taskNotice != m.noticeSeen {
		m.noticeSeen, m.noticeAt, m.noticeFor = m.taskNotice, time.Now(), noticeSeconds()
	}
	if m.taskNotice != "" && time.Since(m.noticeAt) >= m.noticeFor {
		m.taskNotice, m.noticeSeen = "", ""
	}
	return m
}

func noticeSeconds() time.Duration {
	if v, ok := tmux.GetOption("@agent_notice_seconds"); ok {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			return time.Duration(n) * time.Second
		}
	}
	return 10 * time.Second
}

// syncAttachments caches the selected ticket's attachment list so renders and
// keypresses do not stat files; it reloads when the selection or key changes.
func (m Model) syncAttachments() Model {
	key := ""
	if (m.boardDrawer || m.taskForm == "attachments") && m.taskCursor >= 0 && m.taskCursor < len(m.notes) {
		key = m.boardDir + "\x00" + m.notes[m.taskCursor].ID
	}
	if key == m.attachmentsKey {
		return m
	}
	m.attachmentsKey, m.attachments = key, nil
	if key != "" {
		m.attachments, _ = tasks.AttachmentList(m.notesScope, m.boardDir, m.notes[m.taskCursor].ID)
	}
	return m
}

func (m Model) update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case boardLoadMsg:
		if m.dashboard && m.boardDir == "" {
			m = m.boardContext()
		}
		return m, nil
	case boardConfigMsg:
		if msg.err != nil {
			m.taskNotice = "! Board config: " + msg.err.Error()
		} else {
			m.boardConfig = msg.config
			m.setWorkflows(workflow.List(tasks.MainRoot(m.boardDir)))
			m.taskNotice = boardProblemNotice(m.boardDir, msg.config, "✓ Board config reloaded")
		}
		return m, nil
	case agentsEditedMsg:
		m = m.loadAgents()
		if msg.err != nil {
			m.taskNotice = "! " + msg.err.Error()
		}
		return m, nil
	case handoffDoneMsg:
		// The handoff key's own result: reflect the ownership tmux reports now, so
		// the row stops rendering "sized by web" immediately instead of waiting for
		// the periodic readSizeOwners refresh (handoff.go).
		if m.sizeOwners == nil {
			m.sizeOwners = map[string]bool{}
		}
		m.sizeOwners[msg.pane] = msg.web
		m.applyRows()
		return m, nil
	case workflowsEditedMsg:
		m.setWorkflows(workflow.List(tasks.MainRoot(m.boardDir)))
		if msg.err != nil {
			m.taskNotice = msg.err.Error()
		}
		return m, nil
	case taskActionMsg:
		m.taskNotice = msg.Text
		m.setNotes(tasks.List(m.notesScope))
		m.boardHistory, _ = tasks.ReadEvents(m.notesScope, 0)
		return m, nil
	case ticketChatMsg:
		m.chat, m.chatBusy = msg.Chat, false
		return m, nil
	case chatStartedMsg:
		m.chatBusy = false
		m.chat = ticketChat{}
		if msg.Err != nil {
			m.taskNotice = "! Chat: " + msg.Err.Error()
		} else {
			m.taskNotice = "✓ Chat started"
		}
		return m, nil
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		// The key-hint line is drawn separately by view.go, OUTSIDE the
		// viewport — the remainder is the scrollable pane list. (The fixed
		// activity/history panel was removed: user feedback "don't show
		// history in the left pane".)
		m.resizeViewport()
		m.syncViewport()
		return m, nil

	case RefreshMsg:
		m.compact = msg.Compact
		if m.compact { // an edit cannot survive compact mode: discard it, do not save
			m.layoutEdit, m.layoutDraft, m.layoutDirty, m.drag = false, nil, false, nil
		}
		if !m.layoutEdit { // a save from another sidebar shows up here
			m.layouts = loadLayouts()
		}
		m.sessions = msg.Sessions
		m.sizeOwners = msg.SizeOwners
		m.webStatus = msg.Web
		m.theme = msg.Theme
		m.icons = msg.Icons
		m.dialogs = msg.Dialogs
		if msg.Avatar != m.avatar {
			m.avatar = msg.Avatar
			m.resizeViewport()
		}
		m.applyRows()
		resume := m.resumeAnim()
		// Follow focus: when the user switches to another agent pane in this
		// window, the highlight moves to it (the cursor stays free for j/k
		// until focus changes again).
		if f := focusedPane(m.sessions, m.windowID); f != "" && f != m.lastFocus {
			m.lastFocus = f
			if idx, ok := paneIndexOf(m.rows, f); ok && idx != m.cursor {
				m.cursor = idx
				m.cursorDirty = true
				m.syncViewport()
			}
		}

		avatarCmd := m.digestKick()

		// The bottom summary panel (part 6, replacing the "i" popup) tracks
		// the pane CURRENTLY UNDER THE CURSOR, always refetching git/activity
		// every periodic tick — no more gating on the popup (the detail popup was
		// removed entirely, real user feedback: "show it directly at the
		// root"). detailRefreshCmd returns nil itself when there's no pane
		// under the cursor.
		m.metricTick++
		if m.dashboard && !m.metricBusy && (m.metricTick == 1 || m.metricTick%4 == 0) {
			m.metricBusy = true
			return m, tea.Batch(m.detailRefreshCmd(), avatarCmd, resume, m.metricRefreshCmd())
		}
		return m, tea.Batch(m.detailRefreshCmd(), avatarCmd, resume)

	case metricMsg:
		m.metricBusy = false
		if msg.Scope == m.notesScope || m.notesScope == "" {
			m.metricState, m.metricScope = msg.State, msg.Scope
		}
		return m, nil

	case refreshTickMsg:
		// Steady tick: ask for fresh data AND schedule the next tick itself.
		// Kept separate from refreshRequestMsg so a burst of SIGUSR1 doesn't
		// double the number of ticks running.
		// A hidden window refreshes only every hiddenRefreshEvery ticks: each
		// refresh forks tmux and ps. Focus sends SIGUSR1, which refreshes at once.
		if m.windowHidden() {
			m.hiddenTicks++
			if m.hiddenTicks%hiddenRefreshEvery != 0 {
				return m, tickRefreshCmd()
			}
		}
		return m, tea.Batch(refreshCmd(), tickRefreshCmd())

	case refreshRequestMsg:
		resume := m.resumeAnim() // before returning m: it clears animPaused
		return m, tea.Batch(refreshCmd(), resume)

	case detailMsg:
		m.applyDetailMsg(msg)
		if m.dashboard && m.metricScope != m.notesScope && !m.metricBusy {
			m.metricBusy = true
			return m, m.metricRefreshCmd()
		}
		return m, nil

	case portScanMsg:
		m.portsByPane = computePortsByPane(m.sessions, msg.Listening, msg.Snapshot)
		m.applyRows()
		return m, nil

	case sessionNamesMsg:
		m.sessionNames = msg.Names
		m.applyRows()
		return m, nil

	case removeResultMsg:
		if msg.Success {
			m.removeConfirmOpen = false
			m.removeConfirmError = ""
			if msg.Undo != nil {
				m.lastRemoved = msg.Undo
			}
			// Fetch the new list RIGHT AWAY — the window/worktree just
			// disappeared, don't wait for the next periodic tick to see it.
			return m, refreshCmd()
		}
		// The error stays in the popup so the user sees it and can retry
		// (like the reference implementation's confirm_remove: the popup
		// does NOT auto-close on error).
		m.removeConfirmError = msg.Err
		m.syncViewport()
		return m, nil

	case cursorLoadedMsg:
		// Comes from tmux at startup — apply it directly, WITHOUT setting
		// cursorDirty (otherwise the next AnimTick would write the exact
		// value just read right back). @sidebar_cursor is shared by every
		// sidebar, so once this sidebar knows which pane is focused in its
		// own window (focus following, RefreshMsg), that wins: the shared
		// value is some other window's selection.
		if m.lastFocus != "" {
			return m, nil
		}
		m.cursor = clampCursor(msg.Value, paneRowCount(m.rows))
		m.syncViewport()
		return m, nil

	case repoFilterLoadedMsg:
		m.repoFilter = msg.Value
		m.applyRows()
		return m, nil

	case cursorSavedMsg:
		m.cursorSaveInFlight = false
		if msg.Success {
			m.cursorDirty = false
		}
		return m, nil

	case repoFilterSavedMsg:
		m.repoFilterSaveInFlight = false
		if msg.Success {
			m.repoFilterDirty = false
		}
		return m, nil

	case hiddenPollMsg:
		if !m.animPaused {
			return m, nil
		}
		if !windowVisibleNow(m.windowID) {
			return m, hiddenPollCmd()
		}
		m.animPaused = false
		return m, tea.Batch(refreshCmd(), tickAnimCmd())

	case AnimTickMsg:
		if m.windowHidden() {
			m.animPaused = true
			return m, hiddenPollCmd()
		}
		m.animFrame++
		// The bubble's height follows what the avatar says (bubbleRows),
		// which can change between refreshes (the hour turns): keep the
		// list's height in step so the frame never outgrows the pane.
		if m.height > 0 && m.viewport.Height != max(0, m.height-footerHeight-m.listTop()) {
			m.resizeViewport()
		}
		if m.animFrame%2 == 0 {
			m.syncViewport() // marquee: one step every 2 ticks (~400ms)
		}
		cmds := []tea.Cmd{tickAnimCmd()}
		// Debounce: collapse every change since the previous AnimTick into
		// exactly ONE tmux write here per kind — don't fire another one
		// while the previous write is still waiting for tmux to respond
		// (cursorSaveInFlight/...).
		if m.cursorDirty && !m.cursorSaveInFlight {
			m.cursorSaveInFlight = true
			cmds = append(cmds, saveCursorCmd(m.cursor))
		}
		if m.repoFilterDirty && !m.repoFilterSaveInFlight {
			m.repoFilterSaveInFlight = true
			cmds = append(cmds, saveRepoFilterCmd(m.repoFilter))
		}
		return m, tea.Batch(cmds...)

	case tea.KeyMsg:
		return m.handleKey(msg)

	case tea.MouseMsg:
		return m.handleMouse(msg)
	}

	return m, nil
}
