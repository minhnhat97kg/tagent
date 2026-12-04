package sidebar

import (
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

func (m standaloneModel) View() string {
	if m.w == 0 {
		return ""
	}
	lw := m.leftWidth()
	left := m.leftView
	if left == "" && lw > 0 {
		left = lipgloss.NewStyle().Width(lw).Height(m.h).MaxHeight(m.h).Render(m.left.View())
	}
	if m.layout == layoutDashboard {
		return left
	}
	rw, rh := m.rightSize()

	dim := lipgloss.NewStyle().Foreground(m.left.theme.TextDim)
	title := "no agent selected — N starts one in this directory"
	hint := [][2]string{{"N", "new agent"}, {"z", "layout: " + layoutNames[m.layout]}}
	if m.paneID != "" {
		title = m.paneID
		if m.paneID == m.shell && m.selected() == "" {
			title = "shell"
			hint = [][2]string{{"N", "start an agent"}}
		}
		if r, ok := paneRowAt(m.left.rows, m.left.cursor); ok {
			title = r.Base + " · " + string(r.Agent) + " · " + string(r.Status)
		}
		if m.focusRight {
			hint = [][2]string{{"typing into the agent", ""}, {"ctrl+]", "leave"}, {"ctrl+\\", "leave"}, {"click list", "leave"}}
		} else {
			hint = append([][2]string{{"enter", "type"}}, hint...)
		}
	}
	th := m.left.theme
	frame := th.Border
	if m.focusRight {
		frame = th.BorderFocus
	}
	fs := lipgloss.NewStyle().Foreground(frame)
	tl, tr, bl, br, hz, vt := "╭", "╮", "╰", "╯", "─", "│"
	if m.focusRight { // heavy border while typing into the agent
		tl, tr, bl, br, hz, vt = "┏", "┓", "┗", "┛", "━", "┃"
	}
	ts := lipgloss.NewStyle().Foreground(th.TextPrimary).Bold(true)
	label := " " + ansi.Truncate(title, max(1, rw-4), "…") + " "
	lines := []string{fs.Render(tl+hz) + ts.Render(label) + fs.Render(strings.Repeat(hz, max(0, rw-ansi.StringWidth(label)-1))+tr)}
	body := strings.Split(strings.TrimRight(m.screen, "\n"), "\n")
	if len(body) > rh { // keep the bottom: that's where the agent's prompt is
		body = body[len(body)-rh:]
	}
	skipped := len(strings.Split(strings.TrimRight(m.screen, "\n"), "\n")) - len(body)
	edge := fs.Render(vt)
	for i, l := range body {
		l = ansi.Truncate(l, rw, "")
		if m.cursorOn && i+skipped == m.cy && m.cx < rw {
			l = withCursor(l, m.cx, rw, m.focusRight)
		}
		lines = append(lines, edge+l+"\x1b[0m"+strings.Repeat(" ", max(0, rw-ansi.StringWidth(l)))+edge)
	}
	for len(lines) < rh+1 {
		lines = append(lines, edge+strings.Repeat(" ", rw)+edge)
	}
	lines = append(lines, fs.Render(bl+strings.Repeat(hz, rw)+br))
	keyStyle := lipgloss.NewStyle().Foreground(th.Accent).Bold(true)
	var hints []string
	for _, h := range hint {
		if h[1] == "" {
			hints = append(hints, dim.Render(h[0]))
			continue
		}
		hints = append(hints, keyStyle.Render(h[0])+" "+dim.Render(h[1]))
	}
	lines = append(lines, " "+ansi.Truncate(strings.Join(hints, "  "), max(0, rw), "…"))
	// Joined by hand: lipgloss re-measuring every ANSI line of the agent's
	// screen on each poll was the main cost of a frame.
	sep := dim.Render("│")
	leftLines := strings.Split(left, "\n")
	var b strings.Builder
	for i := 0; i < m.h; i++ {
		l, r := "", ""
		if i < len(leftLines) {
			l = leftLines[i]
		}
		if i < len(lines) {
			r = lines[i]
		}
		if lw > 0 {
			b.WriteString(l)
			b.WriteString(strings.Repeat(" ", max(0, lw-ansi.StringWidth(l))))
			b.WriteString(sep)
		}
		b.WriteString(r)
		b.WriteString("\x1b[0m")
		if i < m.h-1 {
			b.WriteByte('\n')
		}
	}
	return b.String()
}

// withCursor draws the agent's cursor at column x of an ANSI line: reversed
// while typing into it, underlined otherwise.
func withCursor(line string, x, width int, active bool) string {
	line += strings.Repeat(" ", max(0, x+1-ansi.StringWidth(line)))
	cell := ansi.Strip(ansi.Cut(line, x, x+1))
	if cell == "" {
		cell = " "
	}
	style := "\x1b[4m"
	if active {
		style = "\x1b[7m"
	}
	return ansi.Cut(line, 0, x) + style + cell + "\x1b[0m" + ansi.Cut(line, x+1, max(x+1, width))
}
