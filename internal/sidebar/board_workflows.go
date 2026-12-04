package sidebar

import (
	"fmt"
	"slices"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"tagent/internal/tasks"
	"tagent/internal/workflow"
)

// setWorkflows replaces the workflow list and keeps the selection on the same name.
func (m *Model) setWorkflows(ws []workflow.Workflow) {
	name := ""
	if m.workflowCursor >= 0 && m.workflowCursor < len(m.boardWorkflows) {
		name = m.boardWorkflows[m.workflowCursor].Name
	}
	m.boardWorkflows = ws
	if i := slices.IndexFunc(ws, func(w workflow.Workflow) bool { return w.Name == name }); name != "" && i >= 0 {
		m.workflowCursor = i
	}
	m.workflowCursor = max(0, min(m.workflowCursor, len(ws)-1))
}

// workflowLines lists the repo's and global workflows: name, scope, jobs and
// how many tickets are running through each.
func (m Model) workflowLines(width int) []string {
	if len(m.boardWorkflows) == 0 {
		return []string{m.boardStyle(m.theme.TextDim).Render("No workflows · tagent workflow new <name>")}
	}
	dim := m.boardStyle(m.theme.TextMuted)
	var lines []string
	for i, w := range m.boardWorkflows {
		scope := "local"
		if w.Global {
			scope = "global"
		}
		info := fmt.Sprintf("%s · %d jobs", scope, len(w.Jobs))
		if w.Err != nil {
			info = m.boardStyle(m.theme.StatusError).Render("error: " + w.Err.Error())
		}
		active := 0
		for _, t := range m.notes {
			if t.Workflow == w.Name && !slices.Contains([]string{"done", "closed"}, m.boardConfig.Lane(t.Status)) && t.Status != "todo" {
				active++
			}
		}
		run := ""
		if active > 0 {
			run = "  " + m.boardStyle(m.theme.StatusRunning).Render(fmt.Sprintf("● %d running", active))
		}
		mark := "▸ "
		if m.focus == cardWorkflows && i == m.workflowCursor {
			mark = "❯ "
		}
		lines = append(lines, boardFit(mark+m.boardStyle(m.theme.TextPrimary).Bold(true).Render(w.Name)+"  "+dim.Render(info)+run, width))
	}
	return lines
}

// paneColSep separates the columns of a split card (Tasks detail, Workflows flow).
const paneColSep = " │ "

// flowLines draws the workflow two lines per status, like ticket rows:
// icon, status, who acts there and how many tickets sit in it; then where it can go.
func (m Model) flowLines(width int) []string {
	selectedWorkflow := ""
	if len(m.notes) > 0 {
		selectedWorkflow = m.notes[m.taskCursor].Workflow
	}
	if m.flowWorkflow != "" {
		w := workflow.Load(m.flowWorkflow)
		if w.Err != nil {
			return []string{w.Err.Error()}
		}
		cfg, err := tasks.ConfigForTask(m.boardDir, m.boardConfig, tasks.Task{Workflow: w.File})
		if err != nil {
			return []string{err.Error()}
		}
		m.boardConfig = cfg
		selectedWorkflow = w.Name
	} else if len(m.notes) > 0 {
		cfg, err := tasks.ConfigForTask(m.boardDir, m.boardConfig, m.notes[m.taskCursor])
		if err != nil {
			return []string{err.Error()}
		}
		m.boardConfig = cfg
	}
	statuses := m.boardConfig.Statuses
	if len(statuses) == 0 {
		for _, id := range m.boardConfig.Columns {
			statuses = append(statuses, tasks.Status{ID: id})
		}
	}
	idw := 0
	for _, s := range statuses {
		idw = max(idw, ansi.StringWidth(s.ID))
	}
	dim := m.boardStyle(m.theme.TextMuted)
	var lines []string
	for _, s := range statuses {
		glyph, color := m.boardGlyph(s.ID)
		who := "you move it"
		switch {
		case s.Role != "":
			who = s.Role
			if r, ok := m.boardConfig.Roles[s.Role]; ok {
				if r.Tier != "" {
					who += " · tier " + r.Tier
				} else {
					who += " · " + strings.TrimSpace(r.Agent+" "+r.Model)
				}
			}
			working, panes := 0, 0
			for _, r := range m.rows {
				if agent, ticket, ok := strings.Cut(r.BoardTarget, "#"); ok && agent == s.Role && r.PaneID != "" {
					same := false
					for _, t := range m.notes {
						if t.ID == ticket && t.Workflow == selectedWorkflow {
							same = true
						}
					}
					if !same {
						continue
					}
					panes++
					if r.Status.IsActive() {
						working++
					}
				}
			}
			switch {
			case working > 0:
				who += " · " + m.boardStyle(m.theme.StatusRunning).Render(fmt.Sprintf("● %d working", working))
			case panes > 0:
				who += " · ○ idle"
			}
		case s.Run != "":
			who = "ci: " + strings.SplitN(s.Run, "\n", 2)[0]
			if s.Job != "" {
				who = "run: " + strings.SplitN(s.Run, "\n", 2)[0]
			}
		case s.ID == "blocked":
			who = "waiting for you"
		case m.boardConfig.Lane(s.ID) == "done":
			who = "finished"
		}
		n := 0
		for _, t := range m.notes {
			if t.Status == s.ID && t.Workflow == selectedWorkflow {
				n++
			}
		}
		count := ""
		if n > 0 {
			count = fmt.Sprintf("  (%d)", n)
		}
		lines = append(lines, boardFit(m.boardStyle(color).Render(glyph)+" "+m.boardStyle(m.theme.TextPrimary).Bold(true).Render(s.ID+strings.Repeat(" ", idw-ansi.StringWidth(s.ID)))+"  "+who+count, width))
		var next string
		switch {
		case s.Run != "":
			next = "pass → " + s.Pass + " · fail → " + s.Fail
		case s.Next != nil && len(s.Next) == 0:
			next = "end"
		case s.Next != nil:
			next = "→ " + strings.Join(s.Next, ", ")
		case m.boardConfig.Lane(s.ID) == "done":
			next = "end"
		default:
			next = "→ any status"
		}
		if len(s.Needs) > 0 {
			next = "needs " + strings.Join(s.Needs, ", ") + " · " + next
		}
		if s.Job != "" && s.Run == "" {
			next += " · fail → " + s.Failure
		}
		if s.MaxLoops > 0 {
			next += fmt.Sprintf(" · max %d rejections, then blocked", s.MaxLoops)
		}
		lines = append(lines, boardFit("  "+strings.Repeat(" ", idw)+dim.Render(next), width))
	}
	return lines
}

// workflowCols are the Workflows card's list and job-flow widths. The flow shows
// from width 80 with a workflow to draw; flowW 0 means the list alone.
func (m Model) workflowCols(width int) (listW, flowW int) {
	inner := width - 4
	if width < 80 || len(m.boardWorkflows) == 0 || m.compact && !m.maximized {
		return inner, 0
	}
	sep := ansi.StringWidth(paneColSep)
	listW = (inner - sep) / 2
	return listW, inner - listW - sep
}

// jobFlowLines is the selected workflow's jobs, one line each: id, status, who
// runs it, what it needs. Rows past rows end in "↓ N more". It reads only what
// the workflow already holds.
func (m Model) jobFlowLines(width, rows int) []string {
	if len(m.boardWorkflows) == 0 {
		return nil
	}
	w := m.boardWorkflows[min(m.workflowCursor, len(m.boardWorkflows)-1)]
	dim := m.boardStyle(m.theme.TextMuted)
	var lines []string
	if w.Err != nil {
		lines = append(lines, boardFit(m.boardStyle(m.theme.StatusError).Render("error: "+w.Err.Error()), width))
	}
	for _, j := range w.Jobs {
		who := j.Agent
		switch {
		case j.Run != "":
			who = "run: " + strings.SplitN(j.Run, "\n", 2)[0]
		case j.Uses != "":
			who = "uses " + j.Uses
		}
		line := m.boardStyle(m.theme.TextPrimary).Bold(true).Render(j.ID) + dim.Render("  "+j.Status+"  "+who)
		if len(j.Needs) > 0 {
			line += dim.Render(" · needs " + strings.Join(j.Needs, ", "))
		}
		lines = append(lines, boardFit(line, width))
	}
	if len(lines) > rows {
		hidden := len(lines) - max(0, rows-1)
		lines = append(lines[:max(0, rows-1)], boardFit(dim.Render(fmt.Sprintf("↓ %d more", hidden)), width))
	}
	return lines
}

// workflowCard is the Workflows card, windowed around its cursor, with the
// selected workflow's job flow beside the list when there is room (workflowCols).
// num is the Tab-order number (0: none).
func (m Model) workflowCard(width, height, num int) string {
	listW, flowW := m.workflowCols(width)
	lines := m.workflowLines(listW)
	name, _ := m.cardName(num, "Workflows")
	start := max(0, m.workflowCursor-max(1, height-2)+1)
	body := lines[min(start, len(lines)):]
	if flowW > 0 {
		body = joinCols([][]string{body, m.jobFlowLines(flowW, max(0, height-2))}, []int{listW, flowW}, paneColSep, max(0, height-2))
	}
	return m.boardPanel(name, position(m.workflowCursor, len(m.boardWorkflows)), body, width, height, m.focus == cardWorkflows)
}
