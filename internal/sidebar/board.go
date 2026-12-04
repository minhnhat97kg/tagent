package sidebar

import (
	"fmt"
	"slices"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

func (m Model) boardStyle(c lipgloss.Color) lipgloss.Style { return lipgloss.NewStyle().Foreground(c) }

type tabSpan struct{ x0, x1 int }

// tabStrip is lazygit's "a · [b] · c" title: the active tab bracketed and bold,
// the others muted. Spans are cell offsets from x, for clicks.
func (m Model) tabStrip(labels []string, active, x int) (string, []tabSpan) {
	muted := m.boardStyle(m.theme.TextMuted)
	var b strings.Builder
	var spans []tabSpan
	for i, l := range labels {
		if i > 0 {
			b.WriteString("  ")
			x += 2
		}
		st, txt := muted, l
		if i == active {
			st, txt = m.boardStyle(m.theme.TextPrimary).Bold(true), "["+l+"]"
		}
		b.WriteString(st.Render(txt))
		spans = append(spans, tabSpan{x, x + ansi.StringWidth(txt)})
		x += ansi.StringWidth(txt)
	}
	return b.String(), spans
}

// cardName is "name" and its width (num is ignored: cards carry no number)
// and the title text starts at x = 3 inside the card (after "╭─ ").
func (m Model) cardName(num int, name string) (string, int) {
	s := m.boardStyle(m.theme.TextPrimary).Bold(true).Render(name)
	return s, ansi.StringWidth(s) // num is unused: cards are not numbered
}

// tasksTitle is "☷ Tasks  [todo 1]  doing 2  done 32". When that does not fit
// width (a narrow sidebar), the inactive tabs shrink to a glyph and a count.
func (m Model) tasksTitle(num, width int) (string, []tabSpan) {
	name, w := m.cardName(num, "☷ Tasks")
	active := slices.Index(boardLanes, m.activeLane())
	labels := make([]string, len(boardLanes))
	total := w + 2 - 2 // name, gap, then labels with 2-cell separators
	for i, l := range boardLanes {
		labels[i] = fmt.Sprintf("%s %d", laneShort(l), len(m.laneCards(l)))
		total += ansi.StringWidth(labels[i]) + 2
	}
	if total > width-4-8 { // border plus the "3 of 12" counter
		for i, l := range boardLanes {
			if i != active {
				labels[i] = fmt.Sprintf("%s%d", laneGlyph(l), len(m.laneCards(l)))
			}
		}
	}
	tabs, spans := m.tabStrip(labels, active, 3+w+2)
	return name + "  " + tabs, spans
}

// boardFit operates on terminal cells, without Lip Gloss wrapping a second time.
func boardFit(line string, width int) string {
	if width <= 0 {
		return ""
	}
	line = strings.ReplaceAll(strings.ReplaceAll(line, "\n", " "), "\r", "")
	line = ansi.Truncate(line, width, "…")
	return line + strings.Repeat(" ", max(0, width-ansi.StringWidth(line)))
}

// boardPanel draws a card with exact dimensions even in a short split: the
// title (already styled, tabs included) sits inside the top border, pos
// ("3 of 32") on the bottom border.
func (m Model) boardPanel(title, pos string, lines []string, width, height int, focused bool) string {
	focus, idle := m.theme.BorderFocus, m.theme.Border
	color := idle
	if focused {
		color = focus
	}
	border := m.boardStyle(color)
	// The focused card has a heavy border (┏━┓ ┃ ┗━┛), the others a light rounded one.
	tl, tr, bl, br, hz, vt := "╭", "╮", "╰", "╯", "─", "│"
	if focused {
		tl, tr, bl, br, hz, vt = "┏", "┓", "┗", "┛", "━", "┃"
	}
	width, height = max(4, width), max(3, height)
	label := ansi.Truncate(" "+title+" ", width-3, "…")
	out := []string{border.Render(tl+hz) + label + border.Render(strings.Repeat(hz, max(0, width-3-ansi.StringWidth(label)))+tr)}
	for i := 0; i < height-2; i++ {
		line := ""
		if i < len(lines) {
			line = lines[i]
		}
		out = append(out, border.Render(vt)+" "+boardFit(line, width-4)+" "+border.Render(vt))
	}
	bottom := border.Render(bl + strings.Repeat(hz, width-2) + br)
	if p := " " + pos + " "; pos != "" && ansi.StringWidth(p) <= width-4 {
		bottom = border.Render(bl+strings.Repeat(hz, width-3-ansi.StringWidth(p))) + m.boardStyle(m.theme.TextMuted).Render(p) + border.Render(hz+br)
	}
	return strings.Join(append(out, bottom), "\n")
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}
