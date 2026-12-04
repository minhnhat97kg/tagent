package sidebar

import (
	"maps"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"tagent/internal/scrape"
	"tagent/internal/tmux"
	"tagent/internal/worktree"
)

// loadCursorCmd reads @sidebar_cursor (a subprocess) inside a tea.Cmd,
// without blocking Update. A value that fails to parse (never written, or
// garbage) is treated as 0.
func loadCursorCmd() tea.Cmd {
	return func() tea.Msg {
		raw, ok := tmux.GetOption(tmux.SidebarCursor)
		if !ok {
			return cursorLoadedMsg{Value: 0}
		}
		n, err := strconv.Atoi(raw)
		if err != nil {
			return cursorLoadedMsg{Value: 0}
		}
		return cursorLoadedMsg{Value: n}
	}
}

// loadRepoFilterCmd reads @sidebar_repo_filter at startup. An unrecognized or
// empty value falls back to RepoFilterAll via ParseRepoFilter (popup.go).
func loadRepoFilterCmd() tea.Cmd {
	return func() tea.Msg {
		raw, _ := tmux.GetOption(tmux.SidebarRepoFilter)
		return repoFilterLoadedMsg{Value: ParseRepoFilter(raw)}
	}
}

// saveCursorCmd writes the cursor to @sidebar_cursor (a subprocess) inside a
// tea.Cmd, returning cursorSavedMsg so Update knows whether the write
// succeeded (see cursorDirty — debt 3a Minor 2).
func saveCursorCmd(cursor int) tea.Cmd {
	return func() tea.Msg {
		ok := tmux.SetOptionResult(tmux.SidebarCursor, strconv.Itoa(cursor))
		return cursorSavedMsg{Success: ok}
	}
}

// saveRepoFilterCmd writes the repo filter to @sidebar_repo_filter, with the
// same retry mechanism as saveCursorCmd.
func saveRepoFilterCmd(name string) tea.Cmd {
	return func() tea.Msg {
		ok := tmux.SetOptionResult(tmux.SidebarRepoFilter, name)
		return repoFilterSavedMsg{Success: ok}
	}
}

// selectPaneCmd calls tmux.SelectPane (a subprocess) inside a tea.Cmd,
// without blocking Update.
func selectPaneCmd(paneID, fromPane string) tea.Cmd {
	return func() tea.Msg {
		tmux.SelectPane(paneID, fromPane)
		return nil
	}
}

// refreshCmd calls tmux.QuerySessions() and tmux.GetAllGlobalOptions() (two
// subprocess calls) inside the same tea.Cmd, so the color palette/icons
// (theme.go) reload "on every refresh" as required by the Theme/Icons
// comment — without blocking Update (runs in the separate goroutine
// bubbletea gives this Cmd).
func refreshCmd() tea.Cmd {
	return func() tea.Msg {
		refreshMemo.Lock()
		defer refreshMemo.Unlock()
		if time.Since(refreshMemo.at) >= refreshMemoTTL {
			sessions := tmux.QuerySessions()
			opts := tmux.GetAllGlobalOptions()
			refreshMemo.msg = RefreshMsg{
				Sessions:   sessions,
				Theme:      ThemeFromOptions(opts),
				Icons:      IconsFromOptions(opts),
				Avatar:     avatarConfigFromOptions(opts),
				Compact:    opts["@agent_compact"] == "on",
				Dialogs:    readDialogs(sessions),
				SizeOwners: readSizeOwners(sessions),
				Web:        opts["@agent_web_status"],
			}
			refreshMemo.at = time.Now()
		}
		msg := refreshMemo.msg
		// Panes edit these maps in place (answered dialogs, web status), so each gets a copy.
		msg.Dialogs = maps.Clone(msg.Dialogs)
		msg.SizeOwners = maps.Clone(msg.SizeOwners)
		return msg
	}
}

// refreshMemo: every pane on a socket asks for the same tmux state, and the
// shared server runs them in one process. One fetch serves all panes that ask
// within refreshMemoTTL, instead of each pane forking tmux every 3s.
// ponytail: a time memo, not one shared ticker; with pane ticks spread over 3s this still fetches about once a second.
var refreshMemo struct {
	sync.Mutex
	at  time.Time
	msg RefreshMsg
}

const refreshMemoTTL = time.Second

// readDialogs captures the screen of every waiting agent and parses its
// prompt, so the list can offer the answers inline.
func readDialogs(sessions []tmux.SessionInfo) map[string]scrape.Dialog {
	out := map[string]scrape.Dialog{}
	for _, s := range sessions {
		for _, w := range s.Windows {
			for _, p := range w.Panes {
				if p.Status != tmux.StatusWaiting {
					continue
				}
				if screen, ok := tmux.RunTmux("capture-pane", "-p", "-t", p.PaneID); ok {
					if d, ok := scrape.ParseDialog(screen); ok {
						out[p.PaneID] = d
					}
				}
			}
		}
	}
	return out
}

func tickRefreshCmd() tea.Cmd {
	return tea.Tick(refreshInterval, func(time.Time) tea.Msg {
		return refreshTickMsg{}
	})
}

// tickAnimCmd fires on the wall clock's animInterval boundaries (tea.Every),
// the same clock avatarTick() reads — tea.Tick would drift by the update's
// own time and every few ticks skip a GIF frame (a visible jump).
func tickAnimCmd() tea.Cmd {
	return tea.Every(animInterval, func(time.Time) tea.Msg {
		return AnimTickMsg{}
	})
}

// detailRefreshCmd builds the detailFetchCmd for the pane CURRENTLY UNDER
// THE CURSOR (paneIDAt(m.rows, m.cursor) — no more popup), reusing the
// activity mtime cache ONLY WHEN that cache belongs to this exact pane —
// switching panes makes the old cache meaningless (matches the same
// condition as version 4a's activityRefreshCmd). Returns nil when there's no
// pane under the cursor (empty list, or cursor sitting on a header) — there
// is nothing to ask for.
func (m *Model) detailRefreshCmd() tea.Cmd {
	if m.windowHidden() { // git and ticket reads for a pane nobody sees; the next visible refresh fetches them
		return nil
	}
	id, ok := paneIDAt(m.rows, m.cursor)
	if !ok {
		return nil
	}
	info, _ := paneInfoByID(m.sessions, id)
	return detailFetchCmd(id, info.Path)
}

func hiddenPollCmd() tea.Cmd {
	return tea.Tick(time.Second, func(time.Time) tea.Msg { return hiddenPollMsg{} })
}

// windowVisibleNow asks tmux whether windowID is the active window of an
// attached session. A var so tests can stub it.
var windowVisibleNow = func(windowID string) bool {
	active, clients, _ := strings.Cut(tmux.DisplayMessage(windowID, "#{window_active}:#{session_attached}"), ":")
	return active == "1" && clients != "" && clients != "0"
}

// OpenSettings opens the settings screen (`tagent config`) in a tmux
// popup over the client looking at pane. The popup blocks until closed, so
// it runs as a command; the sidebar picks changed options up on its next
// refresh.
func OpenSettings(pane string) tea.Cmd {
	bin, err := os.Executable()
	if err != nil {
		bin = "tagent"
	}
	if pane == "" { // standalone, outside tmux: no popup, take the terminal
		return tea.ExecProcess(exec.Command(bin, "config"), func(error) tea.Msg { return refreshRequestMsg{} })
	}
	return func() tea.Msg {
		args := []string{"display-popup", "-E", "-w", "76", "-h", "32"}
		// The popup inherits the terminal background, so a dark theme's light
		// text vanished on a light terminal (and vice versa): paint it.
		bg, fg := "colour255", "colour235"
		if t, _ := tmux.GetOption(tmux.AgentTheme); strings.EqualFold(strings.TrimSpace(t), "dark") {
			bg, fg = "colour234", "colour255"
		}
		args = append(args, "-s", "bg="+bg+",fg="+fg)
		if pane != "" {
			args = append(args, "-t", pane)
		}
		tmux.RunTmux(append(args, shellQuote(bin)+" config")...)
		return refreshRequestMsg{}
	}
}

// clearSubagentsCmd unsets @pane_subagents for paneID (a subprocess) inside
// a tea.Cmd — see the "S" key above. The next refresh tick (already
// scheduled every second) picks up the change; no need to force an
// immediate refresh here.
func clearSubagentsCmd(paneID string) tea.Cmd {
	return func() tea.Msg {
		tmux.UnsetPaneOption(paneID, tmux.PaneSubagents)
		return nil
	}
}

// removeConfirmCmd builds the delete command(s) for the confirm popup —
// a single removeCmd in the normal single-row case, or one removeCmd per id
// batched with tea.Batch in bulk mode (removeConfirmPaneIDs non-empty, set
// by the "v"/"x" multi-select flow in handleKey). Consumes
// removeConfirmPaneIDs/selectedPanes: the selection is spent the moment the
// bulk delete is confirmed, same as it is on cancel (handleRemoveConfirmKey
// above).
func (m *Model) removeConfirmCmd(mode worktree.RemoveMode) tea.Cmd {
	if len(m.removeConfirmPaneIDs) == 0 {
		return removeCmd(m.removeConfirmPaneID, mode)
	}
	ids := m.removeConfirmPaneIDs
	m.removeConfirmPaneIDs = nil
	m.selectedPanes = nil
	cmds := make([]tea.Cmd, len(ids))
	for i, id := range ids {
		cmds[i] = removeCmd(id, mode)
	}
	return tea.Batch(cmds...)
}
