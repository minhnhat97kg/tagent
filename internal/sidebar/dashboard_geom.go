package sidebar

import (
	"slices"
	"strings"

	"github.com/charmbracelet/x/ansi"
)

type rect struct{ x, y, w, h int }

// dashGeom is every card's rectangle (h == 0: not shown), shared by the view
// and mouse hit-testing. y counts from the top bar (row 0).
type dashGeom struct {
	wide                           bool
	bw, bh                         int // the body (the viewport the canvas scrolls in), in columns and rows
	agents, usage, comp, tasks, wf rect
	usageLines                     []string
}

// rects are the cards by layout id (see layoutIDs); a card with h 0 is not shown.
func (g dashGeom) rects() map[string]rect {
	return map[string]rect{"agents": g.agents, "usage": g.usage, "comp": g.comp, "tasks": g.tasks, "workflows": g.wf}
}

// interior reports whether (x, y) is inside a card's border.
func (g dashGeom) interior(x, y int) bool {
	for _, r := range g.rects() {
		if r.h > 0 && x > r.x && x < r.x+r.w-1 && y > r.y && y < r.y+r.h-1 {
			return true
		}
	}
	return false
}

// clampScroll keeps the canvas offset on the canvas: it may overflow right and
// down, never past the far edge of its last card.
func (g dashGeom) clampScroll(x, y int) (int, int) {
	maxX, maxY := 0, 0
	for _, r := range g.rects() {
		if r.h > 0 {
			maxX = max(maxX, r.x+r.w-g.bw)
			maxY = max(maxY, r.y+r.h-1-g.bh)
		}
	}
	return max(0, min(x, maxX)), max(0, min(y, maxY))
}

// composite draws the window of the canvas at (scrollX, scrollY) that is width x
// height: each line is the cards covering its row, left to right, with spaces
// between them. rects are screen rows (row 0 is the top bar), so y 1 is the
// first body row.
func composite(rects map[string]rect, cards map[string]string, scrollX, scrollY, width, height int) []string {
	lines := make(map[string][]string, len(cards))
	for id, c := range cards {
		lines[id] = strings.Split(c, "\n")
	}
	out := make([]string, height)
	for i := range out {
		row := scrollY + 1 + i
		var covering []string
		for id, r := range rects {
			if _, ok := lines[id]; ok && r.h > 0 && row >= r.y && row < r.y+r.h {
				covering = append(covering, id)
			}
		}
		slices.SortFunc(covering, func(a, b string) int { return rects[a].x - rects[b].x })
		var b strings.Builder
		col := 0
		for _, id := range covering {
			r := rects[id]
			cell := ""
			if k := row - r.y; k < len(lines[id]) {
				cell = lines[id][k]
			}
			b.WriteString(strings.Repeat(" ", max(0, r.x-col)))
			b.WriteString(ansi.Truncate(cell, r.w, ""))
			b.WriteString(strings.Repeat(" ", max(0, r.w-ansi.StringWidth(cell))))
			col = r.x + r.w
		}
		b.WriteString(strings.Repeat(" ", max(0, scrollX+width-col)))
		out[i] = ansi.Cut(b.String(), scrollX, scrollX+width)
	}
	return out
}

// cardFocus is the focus value of a card's layout id (-1: none, the companion).
func cardFocus(id string) int {
	for f, c := range cardIDs {
		if c == id {
			return f
		}
	}
	return -1
}

// cardIDs are the Tab-order cards by focus value, as layout ids.
var cardIDs = map[int]string{cardAgents: "agents", cardUsage: "usage", cardTasks: "tasks", cardWorkflows: "workflows"}

// focusOrder is the Tab order (focus values): Agents, Usage, Tasks,
// Workflows. Its index + 1 is the card's [n] number.
const (
	cardAgents    = 0
	cardUsage     = 3
	cardTasks     = 2
	cardWorkflows = 4
)

var focusOrder = []int{cardAgents, cardUsage, cardTasks, cardWorkflows}

func paneNum(focus int) int { return slices.Index(focusOrder, focus) + 1 }

// Card minimum heights (borders included): a tall column gives the spare rows
// to the cards that grow, a short one keeps these for as long as it can.
const (
	minAgentsH = 8
	minUsageH  = 8
	minTasksH  = 6
	minWfH     = 8
)

// dashGeometry is the cards' rectangles: the saved layout (layout.json, merged
// onto the default) or the layout being edited; with neither, the default
// (defaultGeometry).
func (m Model) dashGeometry() dashGeom {
	def := m.defaultGeometry()
	if m.maximized { // the focused card fills the body; the others and the companion are hidden
		g := dashGeom{wide: def.wide, bw: def.bw, bh: def.bh}
		full := rect{0, 1, def.bw, def.bh}
		switch m.focus {
		case cardAgents:
			g.agents = full
		case cardUsage:
			g.usage = full
		case cardTasks:
			g.tasks = full
		case cardWorkflows:
			g.wf = full
		}
		g.usageLines = m.usageLines(g.usage.w-4, g.usage.h-2)
		return g
	}
	if m.compact { // the stored layout (or the default) packed up: only the shown built-in panes
		var shown []paneBox
		for _, b := range m.editBoxes() {
			if slices.Contains(m.layoutShown(), b.ID) {
				shown = append(shown, b)
			}
		}
		return m.geometryFrom(packBoxes(shown, compactRows), def)
	}
	if boxes, ok := m.customBoxes(def); ok {
		return m.geometryFrom(boxes, def)
	}
	return def
}

// defaultGeometry: wide = left column (Agents, Usage, Companion)
// beside Tasks over Workflows; narrow or short = all cards stacked in Tab
// order. Every card is always present and the cards together fill the body
// (h-2 rows) exactly: each keeps a minimum height, Tasks and Workflows take
// the spare rows, and a short column shrinks the cards instead of leaving a
// gap under the last one (split).
func (m Model) defaultGeometry() dashGeom {
	w, h := m.width, m.height
	if w <= 0 {
		w = fallbackWidth
	}
	if h <= 0 {
		h = 20
	}
	width := max(6, w-1)
	bh := max(6, h-2) // minus top bar and footer
	g := dashGeom{wide: m.wideLayout(), bw: width, bh: bh}
	left := width
	if g.wide {
		left = min(44, max(38, width*40/100))
	}
	usageRows := 3 // the card's height: 6 body rows on a tall pane fit the quota grid, else 3
	if bh >= 22 {
		usageRows = 6
	}
	usageH := len(m.usageLines(left-4, usageRows)) + 2
	compH, _ := m.companionPanel(left)
	if compH > 0 && bh-compH < map[bool]int{true: 15, false: 24}[g.wide] {
		compH = 0
	}
	// Card sizes follow the viewport, not the content: Usage and the bottom
	// Workflows card are fixed small, Agents takes a set share (all spare rows
	// in the left column when wide), Tasks takes the rest. Lists scroll inside.
	// The focused card is the last to lose rows in a short column.
	last := func(c constraint, focus int) constraint { return c.Last(m.focus == focus) }
	agentsC := func(c constraint) constraint { return last(c.AtLeast(minAgentsH), 0) }
	usageC := func(n int) constraint { return last(Fixed(n).AtLeast(minUsageH), 3) }
	tasksC := last(Fill(1).AtLeast(minTasksH), 2)
	wfC := last(Fixed(minWfH), 4)
	set := func(rs []rect, dst ...*rect) {
		for i, d := range dst {
			*d = rs[i]
		}
	}
	body := rect{0, 1, width, bh}
	if g.wide {
		cols := hsplit(body, Fixed(left), Fill(1))
		lc, rc := cols[0], cols[1]
		lc.h -= compH
		set(vsplit(lc, agentsC(Fill(1)), usageC(minUsageH)), &g.agents, &g.usage)
		if compH > 0 {
			g.comp = rect{0, 1 + bh - compH, left, compH}
		}
		set(vsplit(rc, tasksC, wfC), &g.tasks, &g.wf)
	} else {
		body.h -= compH
		set(vsplit(body, agentsC(Percent(28)), usageC(max(minUsageH, usageH)), tasksC, wfC), &g.agents, &g.usage, &g.tasks, &g.wf)
		if compH > 0 {
			g.comp = rect{0, 1 + bh - compH, width, compH}
		}
	}
	g.usageLines = m.usageLines(g.usage.w-4, g.usage.h-2)
	return g
}

func (r rect) contains(x, y int) bool {
	return r.h > 0 && x >= r.x && x < r.x+r.w && y >= r.y && y < r.y+r.h
}
