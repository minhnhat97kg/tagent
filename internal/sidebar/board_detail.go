package sidebar

import (
	"fmt"
	"slices"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"tagent/internal/tasks"
	"tagent/internal/tmux"
)

func detailRelativeTime(at, now time.Time) string {
	if at.IsZero() {
		return "—"
	}
	d := now.Sub(at)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d/time.Minute))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(d/time.Hour))
	default:
		return fmt.Sprintf("%dd ago", int(d/(24*time.Hour)))
	}
}

func (m Model) detailAgentColor(name string) lipgloss.Color {
	if agent, ok := tmux.ParseAgentType(name); ok {
		return m.theme.AgentColor(agent)
	}
	return m.theme.Accent
}

func (m Model) detailSection(label string, width int) []string {
	return strings.Split(ansi.Wrap(m.boardStyle(m.theme.TextPrimary).Bold(true).Render(label)+" "+m.boardStyle(m.theme.TextDim).Render(strings.Repeat("─", max(0, width-ansi.StringWidth(label)-1))), max(1, width), ""), "\n")
}

// boardWorker is the agent working the ticket and whether it is working now.
// Status-driven tickets have a pane per role (BoardTarget "<role>#<id>"); prefer
// the role of the current status, then any of the ticket's panes, then an
// assignee's pane for manually assigned tasks.
func (m Model) boardWorker(t tasks.Task) string {
	role := ""
	cfg, err := tasks.ConfigForTask(m.boardDir, m.boardConfig, t)
	if err != nil {
		return "! " + err.Error()
	}
	for _, s := range cfg.Statuses {
		if s.ID == t.Status {
			role = s.Role
		}
	}
	var pick *Row
	for i, r := range m.rows {
		if r.IsHeader || r.IsRepoAgent || r.PaneID == "" {
			continue
		}
		agent, task, _ := strings.Cut(r.BoardTarget, "#")
		switch {
		case task == t.ID && agent == role:
			pick = &m.rows[i]
		case pick == nil && task == t.ID:
			pick = &m.rows[i]
		case pick == nil && task == "" && (slices.Contains(t.Assignees, r.Base) || slices.Contains(t.Assignees, agent)):
			pick = &m.rows[i]
		}
	}
	if pick == nil {
		return ""
	}
	name, _, _ := strings.Cut(pick.BoardTarget, "#")
	if name == "" {
		name = pick.Base
	}
	if pick.Status.IsActive() {
		return m.boardStyle(m.theme.StatusRunning).Render("● " + name + " " + string(pick.Status))
	}
	return "○ " + name + " " + string(pick.Status)
}

// boardDetail is the drawer: a summary that never scrolls and the scrolling
// body, exactly rows lines wide-as-w.
func (m Model) boardDetail(w, rows int) []string {
	if w <= 0 || rows <= 0 {
		return nil
	}
	if len(m.notes) == 0 {
		return []string{boardFit("No tasks yet", w)}
	}
	// The comment composer is pinned above the footer so scrolling never hides it.
	var composer []string
	if m.commentBox && rows >= 8 {
		composer = m.commentBoxLines(w)
	}
	summary, body, bodyRows := m.detailLayout(m.notes[m.taskCursor], w, rows-len(composer))
	out := append([]string{}, summary...)
	out = append(out, m.detailViewport(body, w, bodyRows, m.detailScroll)...)
	out = append(out, composer...)
	if len(out) > rows {
		out = out[:rows]
	}
	for len(out) < rows {
		out = append(out, "")
	}
	for i := range out {
		out[i] = boardFit(out[i], w)
	}
	return out
}

// Returns handled=false only for the existing Tasks actions, routed to their forms.
// boardKey routes a key to the focused pane (the same call handleKey makes).
func (m Model) boardKey(key string) (Model, tea.Cmd, bool) {
	return panes[m.focused()].Key(m, key)
}

// detailMaxScroll is how far the drawer body can scroll: the summary and the
// footer take their rows off the top of the window.
func (m Model) detailMaxScroll() int {
	if len(m.notes) == 0 {
		return 0
	}
	w, rows := m.width-4, max(0, m.height-4)
	if m.commentBox && rows >= 8 {
		rows -= len(m.commentBoxLines(w))
	}
	_, body, bodyRows := m.detailLayout(m.notes[m.taskCursor], w, rows)
	return max(0, len(body)-max(0, bodyRows-2))
}
