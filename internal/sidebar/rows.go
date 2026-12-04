package sidebar

import (
	"fmt"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"tagent/internal/agents"
	"tagent/internal/clock"
	"tagent/internal/git"
	"tagent/internal/hook"
	"tagent/internal/roles"
	"tagent/internal/scrape"
	"tagent/internal/tmux"
)

// Row is one line in the list: either a repo group header or an agent pane.
// Icon/color are NOT precomputed here — renderRows looks them up in
// theme.go/Icons at draw time (Status/Agent is raw data, sufficient for the
// lookup).
type Row struct {
	BoardTarget string
	IsHeader    bool
	// Repo agent definitions are display-only rows below running panes.
	IsRepoAgent   bool
	RepoAgentName string
	// Header is the displayed repo group name, meaningful only when
	// IsHeader. This IS the group by git repo root (group.go/GroupPanesByRepo),
	// no longer the tmux session name as in version 3a.
	Header string
	// HeaderFocus is true when this group has a pane that is both active and
	// in the active window (RepoGroup.HasFocus) — used to color the header
	// with Theme.Accent.
	HeaderFocus bool

	// Status/Attention/Agent/Base/PaneID are meaningful only when !IsHeader.
	Status    tmux.PaneStatus
	Attention bool
	Agent     tmux.AgentType
	Base      string
	PaneID    string
	// Ports are the TCP ports currently listening in this pane's process tree
	// (scanned every 10 seconds by a background worker — workers.go), sorted
	// ascending. Empty means no ports (or the first scan hasn't finished yet).
	Ports []int
	// Branch is the pane's git worktree branch name (tmux.PaneInfo.Worktree.Branch,
	// i.e. @pane_worktree_branch — written by the AGENT's own hook, NOT the
	// spawn marker @agent-sidebar-spawned-branch), used for display in the
	// delete-confirmation popup — NOT shown on the row itself (part 3 does
	// not draw a branch label on the pane row, out of scope for task 7).
	//
	// KNOWN LIMITATION (found during manual verification, see task 7 report):
	// this field is empty until the REAL agent has actually run in that pane
	// and its SessionStart hook has reported the "worktree" field — during
	// the first few seconds after spawn (before the agent manages to start
	// up), the delete-confirmation popup shows the paneID instead of the
	// branch name (the fallback right below). This does NOT affect the
	// correctness of the delete itself: worktree.Remove re-reads the real
	// spawn marker from tmux at execution time, independent of this field —
	// this is purely display text. Could be fixed by reading the spawn
	// marker (worktree.ParseSpawnMarkers) via a tea.Cmd right when the popup
	// opens instead of reading the already-available PaneInfo, in exchange
	// for one asynchronous round trip before the popup appears — left for
	// later if needed.
	Branch string
	// SidebarSpawned is true when the window containing this pane was
	// created by the sidebar's spawn flow (tmux.PaneInfo.SidebarSpawned) —
	// the ONLY condition under which the "x" key (delete worktree) has any
	// effect on this row.
	SidebarSpawned bool

	// NeedsConfirm/JustDone: two view-only overlays from part 6 (see the
	// StatusConfirm/StatusDone comment in theme.go) — they do NOT change the
	// real Status, only the displayed icon/color (iconForRow/colorForRow,
	// view.go).
	NeedsConfirm bool
	JustDone     bool
	// Dirty is true when this pane's most recent git fetch (bottom summary
	// panel, detail.go — runs ONLY for the pane under the cursor, not a
	// background worker for every pane; see the comment in workers.go about
	// dropping the continuous git worker entirely) found uncommitted changed
	// files. "Last known": a pane the cursor has never visited in this
	// session always has Dirty == false, not because it's actually clean —
	// a deliberate trade-off to avoid spawning an extra git subprocess for
	// EVERY pane on every tick, per the decision already recorded in
	// workers.go.
	Dirty bool
	// AheadBehind is a short "↑N ↓M" badge from the pane's last-known git
	// fetch (same last-known/cursor-only caching trade-off as Dirty above —
	// see rowExtras.AheadBehind). Empty when never fetched or no upstream.
	AheadBehind string
	// Elapsed is the elapsed time of the current run (elapsedLabel), empty
	// when the pane has no run currently being timed (StartedAt == 0).
	Elapsed string
	// Pinned is true when the user pinned this pane to the top of the list
	// (the "p" key) — process-memory only, lost on sidebar restart (see
	// Model.pinnedPanes).
	Pinned     bool
	SizedByWeb bool
	// Selected is true when this pane is part of the current multi-select
	// (the "v" key), driving bulk delete on "x" — see Model.selectedPanes.
	Selected bool

	// IsSubagentChild is true when this row is a subagent branch drawn
	// nested right under its parent pane row, directly in the root list —
	// NO LONGER inside the detail popup (real user feedback: "show the tree
	// at the root", "shouldn't need to press i to see it"). SubagentLabel is
	// the ALREADY-BUILT branch text (including the ├─/└─ connectors — see
	// treeBranch, view.go), meaningful only when IsSubagentChild. Rows of
	// this kind are NOT counted/landed on by the cursor (see paneRowCount/
	// paneRowAt/rowIndexOfCursor) — exactly like how IsHeader is skipped.
	IsSubagentChild bool
	SubagentLabel   string

	// IsInfoChild is true when this row is the "what it's doing" line drawn
	// nested RIGHT under the agent's name (real user feedback: "the current
	// thinking/process should be shown right under the agent's name").
	// InfoLabel is the user's prompt that has NOT yet become a response
	// (tmux.PaneInfo.Prompt when !PromptIsResponse — written by the hook from
	// OnUserPromptSubmit, part 2), meaningful only when Status==Running: a
	// pane that isn't running has no "current" thing to report — see
	// processLine.
	IsInfoChild bool
	InfoLabel   string
	// InfoAction marks the info line as "the user must act" (ActionLine):
	// drawn in the confirm color instead of muted.
	InfoAction bool
	// InfoKey is set on an answer line of a waiting agent's prompt: the key
	// that picks it.
	InfoKey string
	// GitBranch is the branch shown after the agent's name, on its row.
	GitBranch string
}

// rowExtras bundles data that does NOT come from tmux.QuerySessions() but
// needs to be mixed in when building rows: listening ports (portscan, 10s
// worker) and the session name assigned by the agent (session, 10s worker —
// tmux.PaneInfo.SessionName is left empty at the query layer, see that
// field's comment). Bundled instead of adding two separate parameters so
// buildRows's signature doesn't bloat every time another secondary data
// source is added.
type rowExtras struct {
	Ports        map[string][]int
	SessionNames map[string]string
	// Dirty: cache of "most recent git fetch" keyed by pane id — see the
	// Row.Dirty and Model.dirtyByPane comments.
	Dirty map[string]bool
	// AheadBehind: cache of "most recent git fetch" ahead/behind badge keyed
	// by pane id — same last-known/cursor-only trade-off as Dirty, see
	// Model.aheadBehindByPane.
	AheadBehind map[string]string
	// Pinned: the set of pane ids the user pinned to the top of the list —
	// see Row.Pinned and Model.pinnedPanes.
	Pinned map[string]bool
	// Selected: the multi-select set for bulk delete — see Row.Selected and
	// Model.selectedPanes.
	Selected map[string]bool
	// FilterQuery: a case-insensitive substring filter over agent/name/status
	// (the "/" key) — empty means no filter. Applied in buildRows BEFORE
	// grouping, so a repo group with no matching pane doesn't show up at all.
	FilterQuery string
	// CurrentWindow is the window the sidebar sits in — its header is
	// highlighted.
	CurrentWindow string
	// Dialogs are waiting agents' prompts, shown with their answers.
	Dialogs map[string]scrape.Dialog
	// DialogOpen: panes whose answers are expanded (Enter on the "!" row).
	DialogOpen map[string]bool
}

// buildRows builds the flat row list: group by git repo (group.go) → filter
// by repo (popup.go) → rows. ALWAYS shows every pane status (real user
// feedback: "remove the agent filter tab, always show the list without
// filtering" — the earlier version had an additional Running/Waiting/...
// status filter that has been fully removed).
// processLine returns a pane's currently running prompt — only when the
// pane is Running AND the prompt is still the user's REQUEST, not yet
// overwritten by OnStop into a response (tmux.PaneInfo.Prompt/PromptIsResponse
// — written by the hook from OnUserPromptSubmit/OnStop, part 2). This is the
// most recent "what it's doing" signal available without adding any new
// option/hook: OnUserPromptSubmit writes Prompt at the same time it sets
// Status=Running, and it only changes back (into a response, Status other
// than Running) at OnStop — for the entire run, Prompt IS what the agent is
// doing. Empty when the pane isn't running — there's no "current" thing to
// report.
// ActionLine says what the user has to do for a pane that's blocked on them,
// shown inline under its row. Empty when the agent doesn't need anyone.
func ActionLine(p tmux.PaneInfo) string {
	switch p.Status {
	case tmux.StatusError:
		if p.WaitReason != "" {
			return "failed: " + p.WaitReason
		}
		return "failed — check the pane"
	case tmux.StatusWaiting:
	default:
		// Watchdog flags (internal/scrape/watchdog.go) on a working agent.
		switch {
		case p.Conflict != "":
			return "editing " + p.Conflict
		case p.Stuck != "":
			return "stuck? no activity for " + p.Stuck + "m"
		}
		return ""
	}
	switch {
	case hook.IsPermissionWaitReason(p.WaitReason) && p.WaitReason != "elicitation_dialog":
		return "needs approval"
	case p.WaitReason == "elicitation_dialog":
		return "has a question for you"
	case p.WaitReason == "idle_prompt":
		return "waiting for your input"
	}
	return "needs your input"
}

// elapsedLabel builds the elapsed time of the current run, kept short so it
// fits the last column of the row (herdr lesson 9.1: a secondary token, tight
// budget) — seconds under 1 minute, minutes+seconds under 1 hour, "1h+" from
// 1 hour onward (no need for finer precision here — an agent running past 1
// hour is already unusual enough to be worth flagging, no need to know
// exactly how long). Empty when StartedAt isn't set yet (pane not running —
// ClearRunState already unset @pane_started_at on Stop, see handlers.go).
func elapsedLabel(p tmux.PaneInfo) string {
	return elapsedLabelFromStartedAt(p.StartedAt)
}

// elapsedLabelFromStartedAt is the shared logic used by elapsedLabel (single
// pane) and groupElapsedLabel (whole repo group) — factored out so the
// seconds/minutes/hours formatting rule isn't duplicated.
func elapsedLabelFromStartedAt(startedAt int64) string {
	if startedAt <= 0 {
		return ""
	}
	secs := clock.NowUnix() - startedAt
	switch {
	case secs < 0:
		return ""
	case secs < 60:
		return fmt.Sprintf("%ds", secs)
	case secs < 3600:
		return fmt.Sprintf("%dm%ds", secs/60, secs%60)
	default:
		return "1h+"
	}
}

// aheadBehindLabel builds the short "↑N ↓M" badge shown on a pane row from
// its git.AheadBehind (nil when the branch has no upstream, or the fetch
// hasn't run yet — both render as empty, no badge). Ahead/behind are shown
// only when non-zero, so a branch that's merely behind doesn't show a
// pointless "↑0".
func aheadBehindLabel(ab *git.AheadBehind) string {
	if ab == nil || (ab.Ahead == 0 && ab.Behind == 0) {
		return ""
	}
	var parts []string
	if ab.Ahead > 0 {
		parts = append(parts, fmt.Sprintf("↑%d", ab.Ahead))
	}
	if ab.Behind > 0 {
		parts = append(parts, fmt.Sprintf("↓%d", ab.Behind))
	}
	return strings.Join(parts, " ")
}

// paneUnitRows builds exactly ONE block of rows for a single pane: the pane
// row, then (if present) the "what it's doing" line and the subagent tree
// nested right below it — SEPARATED from buildRows so it can be called from
// both the priority branch and the group-by-repo branch without duplicating
// code.
func paneUnitRows(p tmux.PaneInfo, extras rowExtras) []Row {
	rows := []Row{{
		Status:         p.Status,
		Attention:      p.Attention,
		Agent:          p.Agent,
		Base:           computeBaseName(p, extras),
		BoardTarget:    p.BoardTarget,
		PaneID:         p.PaneID,
		Ports:          extras.Ports[p.PaneID],
		Branch:         p.Worktree.Branch,
		SidebarSpawned: p.SidebarSpawned,
		NeedsConfirm:   needsConfirm(p.Status, p.WaitReason),
		JustDone:       p.Unseen,
		Dirty:          extras.Dirty[p.PaneID],
		AheadBehind:    extras.AheadBehind[p.PaneID],
		Elapsed:        elapsedLabel(p),
		Pinned:         extras.Pinned[p.PaneID],
		Selected:       extras.Selected[p.PaneID],
		GitBranch:      PaneBranch(p),
	}}
	// The line nested under the agent's name: what the user must do
	// (ActionLine) when the agent is blocked on them — nothing otherwise,
	// matching the expanded view (user feedback: "keep the list compact").
	if d, ok := extras.Dialogs[p.PaneID]; ok {
		// Approval inbox: the question and its answers right in the list;
		// with the cursor on this agent, the option's key answers it.
		q := stripEmoji(d.Question)
		if !extras.DialogOpen[p.PaneID] {
			// Collapsed: just the "!" — Enter reveals the answers.
			rows = append(rows, Row{IsInfoChild: true, InfoLabel: q + " · enter", InfoAction: true})
		} else {
			rows = append(rows, Row{IsInfoChild: true, InfoLabel: q, InfoAction: true})
			for _, o := range d.Options {
				rows = append(rows, Row{IsInfoChild: true, InfoLabel: stripEmoji(o.Label), InfoKey: o.Key})
			}
		}
	} else if action := ActionLine(p); action != "" {
		rows = append(rows, Row{IsInfoChild: true, InfoLabel: action, InfoAction: true})
	}
	// The subagent branch nested RIGHT after that — "show the tree at the
	// root", not inside the detail popup (real user feedback, part 6). Empty
	// when the pane has no subagents (subagentRows, view.go).
	rows = append(rows, subagentRows(p.Subagents)...)
	return rows
}

// computeBaseName is the display name shown on a pane row: the agent-given
// session name (tmux.PaneInfo.SessionID → extras.SessionNames) if known,
// else the basename of the pane's path. Factored out of paneUnitRows so
// matchesFilterQuery can match against the SAME name the user sees, not the
// raw path.
func computeBaseName(p tmux.PaneInfo, extras rowExtras) string {
	if p.Name != "" {
		return p.Name
	}
	base := filepath.Base(p.Path)
	if p.SessionID != "" {
		if name, ok := extras.SessionNames[p.SessionID]; ok && name != "" {
			base = name
		}
	}
	return base
}

// matchesFilterQuery reports whether a pane matches the "/" text filter — a
// case-insensitive substring match against the displayed name, the agent
// name, or the status string. query is assumed already lowercased/trimmed
// by the caller (buildRows).
func matchesFilterQuery(p tmux.PaneInfo, extras rowExtras, query string) bool {
	if strings.Contains(strings.ToLower(computeBaseName(p, extras)), query) {
		return true
	}
	if strings.Contains(strings.ToLower(string(p.Agent)), query) {
		return true
	}
	return strings.Contains(strings.ToLower(string(p.Status)), query)
}

// buildRows builds the agent list in tmux order — session, window, pane,
// exactly like the status bar (user feedback: "sort by window position") —
// under one small header per window that has agents ("3 window"; prefixed
// with the session name when there are several sessions), so it's clear
// which window each pane is in. The sidebar's own window is highlighted. A
// pane that needs the user stays in place and carries an inline action line
// (ActionLine). The repo filter (r) and text filter (/) still apply.
func buildRows(sessions []tmux.SessionInfo, repoFilter string, extras rowExtras) []Row {
	// Repo of each pane, keyed by path (a pane's repo depends only on it).
	repoOf := map[string]string{}
	if repoFilter != RepoFilterAll {
		for _, g := range GroupPanesByRepo(sessions) {
			for _, p := range g.Panes {
				repoOf[p.Path] = g.Name
			}
		}
	}
	query := strings.ToLower(strings.TrimSpace(extras.FilterQuery))
	var rows []Row
	for _, s := range sessions {
		for _, w := range byTask(s.Windows) {
			var unit []Row
			for _, p := range w.Panes {
				if repoFilter != RepoFilterAll && repoOf[p.Path] != repoFilter {
					continue
				}
				if query != "" && !matchesFilterQuery(p, extras, query) {
					continue
				}
				unit = append(unit, paneUnitRows(p, extras)...)
			}
			if len(unit) == 0 {
				continue
			}
			title := w.WindowIndex + " " + w.WindowName
			if len(sessions) > 1 {
				title = s.SessionName + ":" + title
			}
			current := extras.CurrentWindow != "" && w.WindowID == extras.CurrentWindow
			rows = append(rows, Row{IsHeader: true, Header: title, HeaderFocus: current})
			rows = append(rows, unit...)
		}
	}
	return rows
}

// taskOf is the ticket a pane works on: board panes are named "<role>-<ticket>" (or "<role>#<ticket>");
// "" for any other pane.
func taskOf(name string) string {
	if i := strings.LastIndexAny(name, "-#"); i >= 0 {
		if _, err := strconv.Atoi(name[i+1:]); err == nil {
			return name[i+1:]
		}
	}
	return ""
}

// byTask orders windows so the agents of one ticket sit together; windows without a ticket
// (self-created or manual agents) come first. Stable, so everything else keeps its order.
func byTask(ws []tmux.WindowInfo) []tmux.WindowInfo {
	key := func(w tmux.WindowInfo) string {
		for _, p := range w.Panes {
			if t := taskOf(p.Name); t != "" {
				return t
			}
		}
		return ""
	}
	out := append([]tmux.WindowInfo(nil), ws...)
	sort.SliceStable(out, func(i, j int) bool {
		a, b := key(out[i]), key(out[j])
		if a == "" || b == "" {
			return a == "" && b != ""
		}
		if len(a) != len(b) {
			return len(a) < len(b)
		}
		return a < b
	})
	return out
}

// focusedPane is the agent pane the user is looking at in window (its active
// pane), "" when that's not an agent pane (e.g. the sidebar itself).
func focusedPane(sessions []tmux.SessionInfo, window string) string {
	for _, s := range sessions {
		for _, w := range s.Windows {
			if w.WindowID != window {
				continue
			}
			for _, p := range w.Panes {
				if p.PaneActive {
					return p.PaneID
				}
			}
		}
	}
	return ""
}

func repoAgentRows(dir, harness string) []Row {
	rows := []Row{{IsRepoAgent: true, Header: "Global agents"}}
	for _, d := range roles.ListGlobal() {
		rows = append(rows, Row{IsRepoAgent: true, RepoAgentName: d.Name})
	}
	if len(rows) == 1 {
		rows = append(rows, Row{IsRepoAgent: true, RepoAgentName: "(none configured)"})
	}
	rows = append(rows, Row{IsRepoAgent: true, Header: "Local agents"})
	var local []agents.Agent
	for _, a := range agents.List(dir, harness, nil) {
		if a.Source != "global" {
			local = append(local, a)
		}
	}
	if len(local) == 0 {
		return append(rows, Row{IsRepoAgent: true, RepoAgentName: "(none in this repo)"})
	}
	for _, a := range local {
		rows = append(rows, Row{IsRepoAgent: true, RepoAgentName: a.Name})
	}
	return rows
}
