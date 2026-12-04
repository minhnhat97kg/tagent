package sidebar

import (
	"slices"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

func (m Model) dashboardView() string {
	if m.taskForm != "" {
		return m.taskFormView()
	}
	w, h := m.width, m.height
	if w <= 0 {
		w = fallbackWidth
	}
	if h <= 0 {
		h = 20
	}
	if h == 1 {
		return fitLine("tagent", w)
	}
	g := m.dashGeometry()
	sx, sy := g.clampScroll(m.scrollX, m.scrollY)
	if m.layoutEdit { // the pane being moved shows the heavy border; the companion has no card focus
		m.focus = cardFocus(m.layoutSel)
	}
	repo := m.notesScope
	if i := strings.LastIndexByte(repo, '-'); i > 0 {
		repo = repo[:i]
	}
	if repo == "" {
		repo = "current repo"
	}
	bar := m.topBar(repo, max(6, w-1))

	focus := func(f int) bool { return m.focus == f }
	usageName, uw := m.cardName(paneNum(3), "▥ Usage")
	rng, _ := m.tabStrip([]string{"1d", "7d", "30d"}, slices.Index([]int{1, 7, 30}, m.chartDaysOrDefault()), 3+uw+2)
	card := func(r rect, title, pos string, lines []string, focused bool) string {
		return m.boardPanel(title, pos, lines, r.w, r.h, focused)
	}
	cards := map[string]string{
		"agents":    m.agentsCard(g.agents.w, g.agents.h, focus(0)),
		"usage":     card(g.usage, usageName+"  "+rng, "", g.usageLines, focus(3)),
		"tasks":     m.tasksCard(g.tasks.w, g.tasks.h, paneNum(2), focus(2)),
		"workflows": m.workflowCard(g.wf.w, g.wf.h, paneNum(4)),
	}
	if g.comp.h > 0 {
		_, avatar := m.companionPanel(g.comp.w)
		cards["comp"] = card(g.comp, m.boardStyle(m.theme.TextPrimary).Bold(true).Render("◈ Companion"), "", avatar, m.layoutEdit && m.layoutSel == "comp")
	}
	var body string
	if m.subView() {
		body = m.subViewBody(w, max(3, h-2))
	} else {
		body = strings.Join(composite(g.rects(), cards, sx, sy, g.bw, g.bh), "\n")
	}
	help := m.footerHints()
	if m.taskNotice != "" {
		help = " " + m.taskNotice
	}
	switch { // a confirm prompt is never hidden by a notice
	case m.workflowDelete != "":
		help = "Delete workflow " + m.workflowDelete + "? y / n"
	case m.agentDelete != "":
		help = "Delete agent " + m.agentDelete + "? y / n"
	case m.taskDelete:
		help = " Delete task?  y confirm · n cancel"
	}
	footer := lipgloss.NewStyle().Foreground(m.theme.Accent).Bold(true).Render(fitLine(help, max(6, w-1)))
	result := strings.Split(bar+"\n"+body, "\n")
	result = result[:min(len(result), h-1)]
	for len(result) < h-1 { // safety net: the cards normally fill the body
		result = append(result, "")
	}
	result = append(result, footer)
	return strings.Join(result, "\n")
}

// subViewBody is a sub-view's body (subView), w columns by h rows: the board
// config, the workflow view, the ticket detail (beside the tickets when wide) or
// an agent's detail.
func (m Model) subViewBody(w, h int) string {
	for _, s := range subScreens {
		if s.active(m, w) {
			return s.view(m, w, h)
		}
	}
	return "" // unreachable: the agent detail is always active
}

func (m Model) boardConfigBody(w, h int) string {
	lines := m.boardConfigLines(w - 4)
	rows := max(0, h-2)
	start := min(m.boardConfigScroll, max(0, len(lines)-rows))
	return m.boardPanel("Board config · .tasks/board.yaml", "B", lines[start:], w, h, true)
}

func (m Model) flowBody(w, h int) string {
	label := ".tasks/board.yaml"
	if m.flowWorkflow != "" {
		label = m.flowWorkflow
	} else if len(m.notes) > 0 && m.notes[m.taskCursor].Workflow != "" {
		label = m.notes[m.taskCursor].Workflow
	}
	return m.boardPanel("Workflow · "+label, "", m.flowLines(w-4), w, h, true)
}

// drawerWideBody: the ticket drawer beside the tickets, from 100 columns.
func (m Model) drawerWideBody(w, h int) string {
	dw := w * 2 / 5
	left := m.tasksCardAt(min(tasksSizeFor(w-dw, h), sizeList), w-dw, h, 0, false)
	right := m.boardPanel(m.detailTabTitle(), "", m.boardDetail(dw-4, h-2), dw, h, true)
	return lipgloss.JoinHorizontal(lipgloss.Top, left, right)
}

func (m Model) drawerBody(w, h int) string {
	return m.boardPanel(m.detailTabTitle(), "", m.boardDetail(w-4, h-2), w, h, true)
}

// topBar is the one-line header: "tagent · repo" left, key hints right.
func (m Model) topBar(repo string, width int) string {
	left := lipgloss.NewStyle().Foreground(m.theme.TextPrimary).Bold(true).Render("tagent") +
		lipgloss.NewStyle().Foreground(m.theme.TextMuted).Render(" · "+repo)
	right := "? help · , settings"
	if width < 40+lipgloss.Width(right) { // narrow: the web status outranks the key hints
		right = m.webStatus
	} else if m.webStatus != "" {
		right = m.webStatus + " · " + right
	}
	if right == "" || width < lipgloss.Width(left)+1+lipgloss.Width(right) {
		return fitLine(left, width)
	}
	pad := max(1, width-lipgloss.Width(left)-lipgloss.Width(right))
	return left + strings.Repeat(" ", pad) + lipgloss.NewStyle().Foreground(m.theme.TextMuted).Render(right)
}

func fitLine(s string, width int) string {
	if width < 1 {
		return ""
	}
	return ansi.Truncate(s, width, "…")
}
