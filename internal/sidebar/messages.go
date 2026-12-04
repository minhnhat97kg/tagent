package sidebar

import (
	"tagent/internal/scrape"
	"tagent/internal/tmux"
)

// RefreshMsg carries the session list that just finished being queried from
// tmux — the result of a tmux.QuerySessions() call completed inside a
// tea.Cmd, whether triggered by the periodic tick or by SIGUSR1.
type RefreshMsg struct {
	Web        string
	SizeOwners map[string]bool
	Sessions   []tmux.SessionInfo
	Theme      Theme
	Icons      Icons
	Avatar     AvatarConfig
	Compact    bool // @agent_compact: the panes are collapsed (packBoxes)
	// Dialogs: the prompt on screen of each waiting agent (approval inbox).
	Dialogs map[string]scrape.Dialog
}

// AnimTickMsg advances the animation frame, used for the spinner/colors in
// part 3b, and is also the debounce cadence for any locally changed global
// option write (cursor/filter/repo filter).
type AnimTickMsg struct{}

// refreshTickMsg is the periodic tick that triggers one rebuild of the list,
// and schedules itself again for the next tick.
type refreshTickMsg struct{}

// refreshRequestMsg is a request to rebuild the list IMMEDIATELY, without
// waiting for the periodic tick — SIGUSR1 sends this kind via p.Send(). Unlike
// refreshTickMsg: after handling it, it does NOT schedule a new tick, so it
// doesn't stack on top of the regular tick cycle already running.
type refreshRequestMsg struct{}

// cursorLoadedMsg carries the @sidebar_cursor value read from tmux at
// startup — so the cursor position survives reopening the sidebar. This
// value COMES FROM tmux (possibly written by another sidebar in a different
// window), so once applied it does NOT mark cursorDirty — otherwise it would
// write the just-read value right back.
type cursorLoadedMsg struct {
	Value int
}

// cursorSavedMsg is the result of one @sidebar_cursor write. Success = false
// (tmux.SetOptionResult failed) means cursorDirty MUST be left set so the
// next AnimTick retries the write — pays off debt 3a Minor 2
// (global.rs:86-101: flush_pending_cursor_save only clears the flag when
// save_cursor() succeeds).
type cursorSavedMsg struct {
	Success bool
}

// repoFilterLoadedMsg carries the @sidebar_repo_filter value read at
// startup — same reasoning as cursorLoadedMsg: once applied it does not mark
// dirty.
type repoFilterLoadedMsg struct{ Value string }

// repoFilterSavedMsg is the corresponding write result — same
// retry-on-failure mechanism as cursorSavedMsg.
type repoFilterSavedMsg struct{ Success bool }

// boardLoadMsg loads the board config and workflows once at startup.
type boardLoadMsg struct{}

// hiddenPollMsg fires once a second while the animation is paused. The
// refresh that would show a window as visible runs only every
// hiddenRefreshEvery ticks, so the poll asks tmux directly.
type hiddenPollMsg struct{}
