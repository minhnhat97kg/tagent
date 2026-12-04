package sidebar

import (
	"fmt"
	"slices"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"tagent/internal/tasks"
)

// boardColumns are the fixed lanes: todo, in progress, blocked, done, closed.
func (m Model) boardColumns() []string { return m.boardConfig.Lanes() }

// boardGlyph: many statuses, five icons (todo, in progress, blocked, done, closed).
func (m Model) boardGlyph(status string) (string, lipgloss.Color) {
	switch {
	case status == "blocked":
		return "✕", m.theme.StatusError
	case m.boardConfig.Lane(status) == "done":
		return "✓", m.theme.StatusDone
	case m.boardConfig.Lane(status) == "todo":
		return "○", m.theme.TextMuted
	case m.boardConfig.Lane(status) == "closed":
		return "⊘", m.theme.TextMuted
	}
	return "◐", m.theme.Accent
}

func (m Model) boardColor(status string) lipgloss.Color { _, c := m.boardGlyph(status); return c }

func boardTitle(t tasks.Task) string {
	if t.Title != "" {
		return t.Title
	}
	return strings.SplitN(t.Text, "\n", 2)[0]
}

// The board has five fixed lanes however many statuses a workflow defines; a
// card shows its real status.
var boardLanes = []string{"todo", "in progress", "blocked", "done", "closed"}

func (m Model) laneOf(status string) string { return m.boardConfig.Lane(status) }

// needState is a todo card's dependency badge: "waits #12, #15", "ready"
// once every dependency is done, or "" without dependencies. A dependency
// that no longer exists does not hold the card.
func (m Model) needState(t tasks.Task) string {
	if len(t.Needs) == 0 || t.Status != "todo" {
		return ""
	}
	var open []string
	for _, id := range t.Needs {
		done, found, closed := false, false, false
		for _, n := range m.notes {
			if n.ID == id {
				done, found, closed = n.Status == "done", true, n.Status == "closed"
				break
			}
		}
		if closed {
			open = append(open, "closed #"+id)
		} else if found && !done {
			open = append(open, "#"+id)
		}
	}
	if len(open) == 0 {
		return "ready"
	}
	return "waits " + strings.Join(open, ", ")
}

// laneCards lists the ticket indexes in a lane: priority first, then most
// recently updated (same order as the web board).
func (m Model) laneCards(lane string) []int {
	var cards []int
	for i, t := range m.notes {
		if m.laneOf(t.Status) == lane {
			cards = append(cards, i)
		}
	}
	slices.SortStableFunc(cards, func(a, b int) int {
		if r := tasks.PriorityRank(m.notes[a].Priority) - tasks.PriorityRank(m.notes[b].Priority); r != 0 {
			return r
		}
		return m.notes[b].Updated.Compare(m.notes[a].Updated)
	})
	return cards
}

func (m Model) activeLane() string {
	if m.taskCursor >= 0 && m.taskCursor < len(m.notes) {
		return m.laneOf(m.notes[m.taskCursor].Status)
	}
	return boardLanes[0]
}

// setNotes replaces the tickets and keeps the selection on the same ticket id.
func (m *Model) setNotes(notes []tasks.Task) {
	id := ""
	if m.taskCursor >= 0 && m.taskCursor < len(m.notes) {
		id = m.notes[m.taskCursor].ID
	}
	notes = tasks.ByActivity(slices.Clone(notes))
	m.notes = notes
	if i := slices.IndexFunc(notes, func(t tasks.Task) bool { return t.ID == id }); id != "" && i >= 0 {
		m.taskCursor = i
	}
	m.taskCursor = max(0, min(m.taskCursor, len(notes)-1))
	if id == "" { // first load: open on work in progress, else todo, never on done history
		for _, lane := range []string{"in progress", "todo"} {
			if cards := m.laneCards(lane); len(cards) > 0 {
				m.taskCursor = cards[0]
				break
			}
		}
	}
}

// laneStep moves the selection within its lane.
func (m Model) laneStep(step int) Model {
	if len(m.notes) == 0 {
		return m
	}
	order := m.laneCards(m.activeLane())
	pos := slices.Index(order, m.taskCursor)
	m.taskCursor = order[max(0, min(len(order)-1, pos+step))]
	m.detailScroll = 0
	return m
}

// selectLane jumps to a lane at the same row; an empty lane has nothing to select.
func (m Model) selectLane(lane string) Model {
	if len(m.notes) == 0 {
		return m
	}
	row := max(0, slices.Index(m.laneCards(m.activeLane()), m.taskCursor))
	if cards := m.laneCards(lane); len(cards) > 0 {
		m.taskCursor = cards[min(row, len(cards)-1)]
		m.detailScroll = 0
	}
	return m
}

// boardNavigateColumn (h/l) moves to the nearest lane that has tickets.
func (m Model) boardNavigateColumn(key string) Model {
	step := 1
	if key == "h" {
		step = -1
	}
	for i := slices.Index(boardLanes, m.activeLane()) + step; i >= 0 && i < len(boardLanes); i += step {
		if len(m.laneCards(boardLanes[i])) > 0 {
			return m.selectLane(boardLanes[i])
		}
	}
	return m
}

func laneGlyph(lane string) string {
	switch lane {
	case "todo":
		return "○"
	case "in progress":
		return "▶"
	case "blocked":
		return "!"
	case "closed":
		return "⊘"
	}
	return "✓"
}

// laneShort is the lane's name on its tab.
func laneShort(lane string) string {
	if lane == "in progress" {
		return "doing"
	}
	return lane
}

// position is lazygit's "3 of 32", empty for an empty list.
func position(i, n int) string {
	if n == 0 {
		return ""
	}
	return fmt.Sprintf("%d of %d", i+1, n)
}

// boardCardLine is a card on one line: "● review #4 Title" (done lane, collapsed cards).
func (m Model) boardCardLine(idx, width int) string {
	t := m.notes[idx]
	mark, style := "  ", m.boardStyle(m.theme.TextPrimary)
	if idx == m.taskCursor {
		mark, style = "▌ ", style.Bold(true).Foreground(m.theme.Accent)
	}
	status := "●" // a lane's own name (todo, done) would repeat the tab: show the status only when it adds something
	if t.Status != m.laneOf(t.Status) {
		status += " " + t.Status
	}
	badge := ""
	if mark := tasks.PriorityMark(t.Priority); mark != "" {
		badge += m.boardStyle(m.boardColor(t.Status)).Render(" " + mark)
	}
	if state := m.needState(t); state != "" {
		color := m.theme.TextMuted
		if state == "ready" {
			color = m.theme.StatusDone
		}
		badge += m.boardStyle(color).Render(" " + state)
	}
	if t.Workflow != "" {
		badge += m.boardStyle(m.theme.TextMuted).Render(" " + t.Workflow)
	}
	if t.AutoStart {
		badge += m.boardStyle(m.theme.TextMuted).Render(" auto")
	}
	return boardFit(style.Render(mark)+m.boardStyle(m.boardColor(t.Status)).Render(status)+m.boardStyle(m.theme.TextMuted).Render(" #"+t.ID)+badge+" "+style.Render(boardTitle(t)), width)
}

// boardCard: title, then "● status #id role worker"; a blocked card adds its question.
func (m Model) boardCard(idx, width int) []string {
	t := m.notes[idx]
	if lane := m.laneOf(t.Status); lane == "done" || lane == "todo" || lane == "closed" { // todo, done and closed cards: one line
		return []string{m.boardCardLine(idx, width)}
	}
	mark := "  "
	style := m.boardStyle(m.theme.TextPrimary)
	if idx == m.taskCursor {
		mark = "▌ "
		style = style.Bold(true).Foreground(m.theme.Accent)
	}
	role := ""
	if cfg, err := tasks.ConfigForTask(m.boardDir, m.boardConfig, t); err == nil {
		for _, s := range cfg.Statuses {
			if s.ID == t.Status {
				role = s.Role
			}
		}
	}
	if role == "" && len(t.Assignees) > 0 {
		role = t.Assignees[0]
	}
	muted := m.boardStyle(m.theme.TextMuted)
	meta := "  " + m.boardStyle(m.boardColor(t.Status)).Render("● "+t.Status) + muted.Render(" #"+t.ID+" "+role)
	if mark := tasks.PriorityMark(t.Priority); mark != "" {
		meta += m.boardStyle(m.boardColor(t.Status)).Render(" " + mark)
	}
	if state := m.needState(t); state != "" {
		meta += muted.Render(" " + state)
	}
	if t.Workflow != "" {
		meta += muted.Render(" " + t.Workflow)
	}
	if t.AutoStart {
		meta += muted.Render(" auto")
	}
	if worker := m.boardWorker(t); worker != "" {
		meta += " " + worker
	}
	if len(t.Comments) > 0 {
		meta += muted.Render(fmt.Sprintf(" %s%d", m.icons.Message, len(t.Comments)))
	}
	lines := []string{boardFit(style.Render(mark+boardTitle(t)), width), boardFit(meta, width)}
	if t.Status == "blocked" {
		cfg, _ := tasks.ConfigForTask(m.boardDir, m.boardConfig, t)
		_, _, question := tasks.BlockContext(t, cfg, m.boardHistory)
		if question == "" {
			question = "Blocked: reply with @role"
		}
		lines = append(lines, boardFit(style.Render("  "+strings.Join(strings.Fields(question), " ")), width))
	}
	return lines
}

// tasksSize is a Tasks card's tier, picked from its own rect (tasksSizeFor).
type tasksSize int

const (
	sizeCounts tasksSize = iota // the five lane counts
	sizeList                    // the active lane's cards
	sizeDetail                  // the lane list beside the selected ticket
	sizeBoard                   // four lanes side by side
)

// tasksSizeFor picks the Tasks tier from the card's width and height, borders included.
func tasksSizeFor(w, h int) tasksSize {
	switch {
	case h < 6:
		return sizeCounts
	case w < 64:
		return sizeList
	case w >= 100 && h >= 12:
		return sizeBoard
	}
	return sizeDetail
}

// tasksCols are a Tasks card body's column widths and the separator between them.
func tasksCols(size tasksSize, width int) ([]int, string) {
	inner := width - 4
	switch size {
	case sizeDetail:
		lw := (inner - 3) / 2
		return []int{lw, inner - lw - 3}, paneColSep
	case sizeBoard:
		cw := (inner - 3) / 4
		return []int{cw, cw, cw, inner - 3*cw - 3}, " "
	}
	return []int{inner}, ""
}

// tasksColAt is the column under card x (the border and padding come first), -1 in a gap.
func tasksColAt(size tasksSize, width, x int) int {
	widths, sep := tasksCols(size, width)
	start := 2
	for i, w := range widths {
		if x >= start && x < start+w {
			return i
		}
		start += w + ansi.StringWidth(sep)
	}
	return -1
}

// joinCols puts columns side by side, each cut or padded to its width, for rows lines.
func joinCols(cols [][]string, widths []int, sep string, rows int) []string {
	out := make([]string, rows)
	for r := range out {
		parts := make([]string, len(cols))
		for c, col := range cols {
			line := ""
			if r < len(col) {
				line = col[r]
			}
			parts[c] = boardFit(line, widths[c])
		}
		out[r] = strings.Join(parts, sep)
	}
	return out
}

// tasksBoardLanes are the four lanes of the board tier: closed takes done's column while a closed ticket is selected.
func (m Model) tasksBoardLanes() []string {
	lanes := slices.Clone(boardLanes[:4])
	if m.activeLane() == "closed" {
		lanes[3] = "closed"
	}
	return lanes
}

// laneCountLines is the counts tier: every lane with its count, the active lane bold, wrapped to width.
func (m Model) laneCountLines(width int) []string {
	active := m.activeLane()
	var lines []string
	cur := ""
	for _, l := range boardLanes {
		item := fmt.Sprintf("%s %s %d", laneGlyph(l), laneShort(l), len(m.laneCards(l)))
		style := m.boardStyle(m.theme.TextMuted)
		if l == active {
			style = m.boardStyle(m.theme.TextPrimary).Bold(true)
		}
		if cur != "" && ansi.StringWidth(cur)+2+ansi.StringWidth(item) > width {
			lines, cur = append(lines, cur), ""
		}
		if cur != "" {
			cur += "  "
		}
		cur += style.Render(item)
	}
	if cur != "" {
		lines = append(lines, cur)
	}
	return lines
}

// laneLayout is a lane's cards as lines, with the card index owning each line.
func (m Model) laneLayout(lane string, width int) (lines []string, owner []int) {
	for _, idx := range m.laneCards(lane) {
		for _, l := range m.boardCard(idx, width) {
			lines, owner = append(lines, l), append(owner, idx)
		}
	}
	return
}

// laneWindow is the first visible line, keeping the selected card in view.
func (m Model) laneWindow(owner []int, rows int) int {
	last := slices.Index(owner, m.taskCursor)
	for i := last; i >= 0 && i < len(owner) && owner[i] == m.taskCursor; i++ {
		last = i
	}
	return max(0, last+1-rows)
}

// laneLines is a lane's card lines from the window that keeps the selected card in view.
func (m Model) laneLines(lane string, width, rows int) []string {
	lines, owner := m.laneLayout(lane, width)
	return lines[min(m.laneWindow(owner, rows), len(lines)):]
}

// tasksCard is the Tasks card at the size its rect allows (tasksSizeFor): tabs in the title.
func (m Model) tasksCard(width, height, num int, focused bool) string {
	return m.tasksCardAt(tasksSizeFor(width, height), width, height, num, focused)
}

// tasksCardAt draws the Tasks card at a size; the title (tabs) is the same at every size.
// "3 of 32" sits on the bottom border of the list tiers only.
func (m Model) tasksCardAt(size tasksSize, width, height, num int, focused bool) string {
	title, _ := m.tasksTitle(num, width)
	active := m.activeLane()
	cards := m.laneCards(active)
	pos := position(slices.Index(cards, m.taskCursor), len(cards))
	widths, sep := tasksCols(size, width)
	var body []string
	switch size {
	case sizeCounts:
		body, pos = m.laneCountLines(width-4), ""
	case sizeList:
		body = m.laneLines(active, widths[0], height-2)
	case sizeDetail: // the preview is read-only: Details tab, top of the body, no composer
		d := m
		d.detailTab, d.detailScroll, d.commentBox = detailTabDetails, 0, false
		body = joinCols([][]string{m.laneLines(active, widths[0], height-2), d.boardDetail(widths[1], height-2)}, widths, sep, height-2)
	case sizeBoard:
		cols := make([][]string, len(widths))
		for c, lane := range m.tasksBoardLanes() {
			head := fmt.Sprintf("%s %d", laneShort(lane), len(m.laneCards(lane)))
			style := m.boardStyle(m.theme.TextMuted)
			if lane == active {
				head, style = "["+head+"]", m.boardStyle(m.theme.TextPrimary).Bold(true)
			}
			cols[c] = append([]string{style.Render(head)}, m.laneLines(lane, widths[c], height-3)...)
		}
		body = joinCols(cols, widths, sep, height-2)
	}
	return m.boardPanel(title, pos, body, width, height, focused)
}

// tasksCardClick handles a click at (x, y) inside a Tasks card of this size
// (y 0: the title row, whose tabs pick a lane). card reports a click on a ticket.
func (m Model) tasksCardClick(x, y, width, height, num int) (next Model, card bool) {
	if y == 0 {
		_, spans := m.tasksTitle(num, width)
		for i, s := range spans {
			if x >= s.x0 && x < s.x1 {
				return m.selectLane(boardLanes[i]), false
			}
		}
		return m, false
	}
	size := tasksSizeFor(width, height)
	if y >= height-1 || size == sizeCounts {
		return m, false
	}
	widths, _ := tasksCols(size, width)
	col := 0
	if size != sizeList { // the list ignores x, as it always has
		col = tasksColAt(size, width, x)
	}
	lane, rows, row := m.activeLane(), height-2, y-1 // row: the body row under the pointer
	switch {
	case col < 0, size == sizeDetail && col > 0:
		return m, false
	case size == sizeBoard:
		lane, rows, row = m.tasksBoardLanes()[col], height-3, y-2
		if y == 1 { // the lane header
			return m.selectLane(lane), false
		}
	}
	lines, owner := m.laneLayout(lane, widths[col])
	if i := m.laneWindow(owner, rows) + row; i < len(lines) {
		m.taskCursor = owner[i]
		m.detailScroll = 0
		return m, true
	}
	return m, false
}

// needCandidates lists the tickets the selected one may wait for (every ticket
// but itself), in ticket order.
func (m Model) needCandidates() []tasks.Task {
	if m.taskCursor < 0 || m.taskCursor >= len(m.notes) {
		return nil
	}
	id := m.notes[m.taskCursor].ID
	out := make([]tasks.Task, 0, len(m.notes))
	for _, t := range m.notes {
		if t.ID != id {
			out = append(out, t)
		}
	}
	return out
}
