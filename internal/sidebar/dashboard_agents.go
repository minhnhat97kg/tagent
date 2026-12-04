package sidebar

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"tagent/internal/metrics"
	"tagent/internal/tasks"
	"tagent/internal/tmux"
)

// agentsCard is the Agents card at width x height: the Running agents, or the
// Definitions tab (t swaps; the detail takes the whole body, see subView).
func (m Model) agentsCard(width, height int, focused bool) string {
	tabs, _ := m.tabStrip([]string{"Running", "Definitions"}, b2i(m.agentsOpen), 3)
	if m.agentsOpen {
		pos := position(m.agentCursor, len(m.agents))
		if m.agentDetail {
			pos = ""
		}
		return m.boardPanel(tabs, pos, m.agentDefsLines(width-4, height-2), width, height, focused)
	}
	pos := position(m.cursor, paneRowCount(m.rows))
	if slices.Contains(slices.Collect(maps.Values(m.sizeOwners)), true) {
		pos += " · f handoff"
	}
	return m.boardPanel(tabs, pos, m.agentRows(width-4, height-2), width, height, focused)
}

func (m Model) agentLines(width, height int) []string {
	out := []string{m.sectionTitle("◉ Running agents", width, m.focus != cardTasks)}
	cursor := m.cursor
	if m.focus == cardTasks {
		cursor = -1
	}
	rows := strings.Split(renderRowsAt(m.rows, width, cursor, m.theme, m.icons, m.animFrame), "\n")
	if len(rows) == 1 && rows[0] == emptyHint {
		rows = nil
	}
	if len(rows) == 0 {
		rows = []string{"  no agents running"}
	}
	start := 0
	if len(rows) > height-1 {
		// Keep the cursor row and the child rows under it (an approval's
		// answers, subagents) in view.
		idx, _ := rowIndexOfCursor(m.rows, m.cursor)
		end := idx
		for end+1 < len(m.rows) && (m.rows[end+1].IsInfoChild || m.rows[end+1].IsSubagentChild) {
			end++
		}
		start = min(idx, max(0, end-(height-2)))
		start = min(start, len(rows)-(height-1))
	}
	for _, row := range rows[start:min(len(rows), start+height-1)] {
		// No row is selected while another card has focus: drop the cursor column.
		if cursor == -1 {
			row = strings.TrimPrefix(row, noCursorMarker)
		}
		out = append(out, fitLine(row, width))
	}
	for len(out) < height {
		out = append(out, "")
	}
	return out
}

func statusGlyph(s string) string {
	switch s {
	case "done":
		return "✓"
	case "doing":
		return "◐"
	case "blocked":
		return "✕"
	}
	return "○"
}

// taskUsage is "tokens 12.3k" (≥ when some jobs lack usage, — when none).
func (m Model) taskUsage(t tasks.Task) string {
	u := metrics.TicketUsageOf(m.metricState, t, m.boardConfig, m.boardHistory, time.Now())
	switch {
	case len(u.Jobs) == 0 || u.Total.Total == 0 && u.Partial:
		return "tokens —"
	case u.Partial:
		return "tokens ≥" + compactTokens(u.Total.Total)
	}
	return "tokens " + compactTokens(u.Total.Total)
}

func (m Model) taskDetail(width int) []string {
	if len(m.notes) == 0 || m.taskCursor >= len(m.notes) {
		return []string{m.sectionTitle("≡ Detail", width, false), "  select a task"}
	}
	t := m.notes[m.taskCursor]
	assignee := "unassigned"
	if len(t.Assignees) > 0 {
		assignee = strings.Join(t.Assignees, ", ")
	}
	return []string{m.sectionTitle("≡ Detail", width, false), fitLine(" "+t.Text, width), fitLine(" "+t.Status+" · "+assignee+" · "+m.taskUsage(t), width), fitLine(" "+t.ID, width)}
}

func (m Model) sectionTitle(label string, width int, focused bool) string {
	st := lipgloss.NewStyle().Foreground(m.theme.TextPrimary).Bold(true)
	return st.Render(fitLine(" "+label, width))
}

// agentRows is the Agents card body: running agents (definitions live in Roles).
// Under 3 body rows (a card under 5 rows) it is a count: agents, running, waiting, other.
func (m Model) agentRows(width, height int) []string {
	if height < 3 {
		total, active, waiting := 0, 0, 0
		for _, row := range m.rows {
			if !isSelectablePaneRow(row) {
				continue
			}
			total++
			switch {
			case row.Status == tmux.StatusWaiting:
				waiting++
			case row.Status.IsActive():
				active++
			}
		}
		text := fmt.Sprintf("%d agents · %d running · %d waiting · %d other", total, active, waiting, total-active-waiting)
		return strings.Split(ansi.Wrap(text, max(1, width), ""), "\n")
	}
	running := m
	running.rows = nil
	for _, row := range m.rows {
		if !row.IsRepoAgent && !row.IsHeader { // window headers ("1 split") are noise here
			running.rows = append(running.rows, row)
		}
	}
	return running.agentLines(width, height+1)[1:]
}

// companionPanel returns the Companion panel's height (0 when the avatar is
// off) and its lines.
func (m Model) companionPanel(width int) (int, []string) {
	if !m.avatar.enabled() {
		return 0, nil
	}
	preview := m
	preview.height = 0
	avatar := preview.renderAvatar(width - 4)
	if n := len(avatar); n > 3 && avatar[n-1] == "" {
		avatar = avatar[:n-1] // the sidebar's spacer row, not needed in a panel
	}
	return len(avatar) + 2, avatar
}
