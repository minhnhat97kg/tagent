package sidebar

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"tagent/internal/agents"
	"tagent/internal/harnessusage"
	"tagent/internal/quota"
	"tagent/internal/roles"
	"tagent/internal/routing"
	"tagent/internal/tasks"
	"tagent/internal/tmux"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

// The Agents card has two tabs: Running (the live panes) and Definitions (t swaps).
// Changes go through agents.Save, so the TUI and web write the same files.

type agentsEditedMsg struct{ err error }

func (m Model) agentHarness() string { h, _ := tmux.GetOption(tmux.AgentOption); return h }

func (m Model) loadAgents() Model {
	name := m.selectedAgentName()
	m.agents = agents.List(m.boardDir, m.agentHarness(), agents.LivePanes())
	if i := slices.IndexFunc(m.agents, func(a agents.Agent) bool { return a.Name == name }); name != "" && i >= 0 {
		m.agentCursor = i
	}
	m.agentCursor = max(0, min(m.agentCursor, len(m.agents)-1))
	m.agentTierNow = tierNow(m.agents)
	return m
}

// tierNow names the candidate each tier in use starts on now, with its reason, from routing.yaml.
// It picks by quota, as the board's dispatch and the web Routing page do.
func tierNow(list []agents.Agent) map[string]string {
	out := map[string]string{}
	var rc routing.Config
	var snap quota.Snapshot
	loaded := false
	for _, a := range list {
		if a.Tier == "" || out[a.Tier] != "" {
			continue
		}
		if !loaded {
			loaded = true
			if c, err := routing.Load(); err == nil {
				rc = c
			}
			snap = quotaGet()
		}
		c, err := rc.Select(a.Tier, snap, harnessusage.Read)
		if err != nil {
			out[a.Tier] = "no candidate (" + err.Error() + ")"
			continue
		}
		out[a.Tier] = c.Ref
		if c.Reason != "" {
			out[a.Tier] += " · " + c.Reason
		}
	}
	return out
}

// pickAgentTier moves the role to its next choice: the fixed harness, then each tier in routing.yaml.
func (m Model) pickAgentTier(a agents.Agent) Model {
	rc, err := routing.Load()
	if err != nil {
		m.taskNotice = "! " + err.Error()
		return m
	}
	choices := []string{""}
	choices = append(choices, slices.Sorted(maps.Keys(rc.Tiers))...)
	next := choices[(slices.Index(choices, a.Tier)+1)%len(choices)]
	b := a
	b.Model, b.Effort, b.Tier = "", "", next
	if next == "" {
		if b.Harness == "" {
			b.Harness = roles.Harness(m.agentHarness())
		}
	} else {
		// A tier role takes no harness, model or context; its candidate in routing.yaml sets the effort.
		b.Harness, b.RoleContext, b.ContextSet = "", tasks.RoleContext{}, true
	}
	if err := agents.Save(m.boardDir, m.agentHarness(), b); err != nil {
		m.taskNotice = "! " + err.Error()
		return m
	}
	m = m.loadAgents()
	if next == "" {
		m.taskNotice = "✓ " + a.Name + " runs on " + b.Harness + " (fixed harness and model)"
	} else {
		m.taskNotice = "✓ " + a.Name + " runs on tier " + next + " · now " + m.agentTierNow[next]
	}
	return m
}

func (m Model) selectedAgent() (agents.Agent, bool) {
	if len(m.agents) == 0 {
		return agents.Agent{}, false
	}
	return m.agents[max(0, min(m.agentCursor, len(m.agents)-1))], true
}

// agentLines is the strip's content: one line per agent, or the selected agent's detail.
func (m Model) agentStripLines(width int) []string {
	if len(m.agents) == 0 {
		return []string{m.boardStyle(m.theme.TextDim).Render("No agents · a add")}
	}
	dim := m.boardStyle(m.theme.TextMuted)
	if a, ok := m.selectedAgent(); ok && m.agentDetail {
		used := strings.Join(a.UsedBy, ", ")
		if len(a.UsedBy) == 0 {
			used = "not used"
		}
		instructions := strings.TrimSpace(a.Instructions)
		row := func(label, value string) string {
			return boardFit(dim.Render(fmt.Sprintf("%-9s", label))+value, width)
		}
		model := a.Model
		if a.Tier != "" {
			model = "from the tier's candidates"
		} else if model == "" {
			model = "default"
		}
		running := dim.Render("idle")
		if a.Running > 0 {
			running = m.boardStyle(m.theme.StatusRunning).Render(fmt.Sprintf("● %d running", a.Running))
		}
		if instructions == "" {
			instructions = "no instructions"
		}
		title := m.boardStyle(m.theme.TextPrimary).Bold(true).Render(a.Name) + "  " + dim.Render(agentScope(a))
		if agentReadOnly(a) {
			title += dim.Render(" · read-only")
		}
		kind, harness := "Harness", a.Harness
		if a.Tier != "" {
			kind, harness = "Tier", a.Tier
		}
		lines := []string{
			boardFit(title, width),
			row(kind, harness),
			row("Model", model),
			row("Used by", used),
			row("Live", running),
			"",
			dim.Render("Instructions"),
		}
		if a.Tier != "" {
			lines = slices.Insert(lines, 2, row("Now", m.agentTierNow[a.Tier]))
		}
		// The whole prompt, wrapped; the card scrolls it (j/k).
		for _, l := range strings.Split(ansi.Wrap(instructions, max(1, width), ""), "\n") {
			lines = append(lines, boardFit(l, width))
		}
		return lines
	}
	// One aligned row per agent: name, harness, model, then the live count.
	short := func(a agents.Agent) string {
		if a.Model == "" {
			return "default"
		}
		return a.Model[strings.LastIndex(a.Model, "/")+1:]
	}
	nameW, harnessW, modelW := 0, 0, 0
	for _, a := range m.agents {
		nameW, harnessW, modelW = max(nameW, lipgloss.Width(a.Name)), max(harnessW, lipgloss.Width(a.Harness)), max(modelW, lipgloss.Width(short(a)))
	}
	// The local/global column only when the whole row fits; a cut "…" says nothing.
	scope := func(a agents.Agent) string {
		if 2+nameW+2+harnessW+2+modelW+2+len("global") > width {
			return ""
		}
		return "  " + m.boardStyle(m.theme.TextDim).Render(agentScope(a))
	}
	var lines []string
	for i, a := range m.agents {
		mark := "  "
		if m.focus == cardAgents && i == m.agentCursor {
			mark = "❯ "
		}
		model := short(a)
		model += strings.Repeat(" ", modelW-lipgloss.Width(model))
		run := ""
		if a.Running > 0 {
			run = "  " + m.boardStyle(m.theme.StatusRunning).Render(fmt.Sprintf("● %d", a.Running))
		}
		name := m.boardStyle(m.theme.TextPrimary).Bold(true).Render(a.Name) + strings.Repeat(" ", nameW-lipgloss.Width(a.Name))
		lines = append(lines, boardFit(mark+name+"  "+dim.Render(a.Harness+strings.Repeat(" ", harnessW-lipgloss.Width(a.Harness))+"  "+model)+scope(a)+run, width))
	}
	return lines
}

// agentScope is "global" (~/.config/tagent) or "local" (.tasks/agents, a
// legacy harness directory, or board.yaml).
func agentScope(a agents.Agent) string {
	if a.Source == "global" {
		return "global"
	}
	return "local"
}

// agentReadOnly is a global file or a legacy harness file: shown, never written.
func agentReadOnly(a agents.Agent) bool {
	return a.Source == "global" || a.Source == "legacy"
}

// agentDefsLines is the Definitions body at height rows: the agent list windowed
// around its cursor, or the selected agent's detail, which scrolls (j/k).
func (m Model) agentDefsLines(width, height int) []string {
	lines := m.agentStripLines(width)
	rows := max(1, height)
	if m.agentDetail {
		off := min(max(0, m.detailScroll), max(0, len(lines)-rows))
		view := slices.Clone(lines[off:min(len(lines), off+rows)])
		if below := len(lines) - off - rows; below > 0 { // the last row says how much is hidden
			view[len(view)-1] = m.boardStyle(m.theme.TextDim).Render(fmt.Sprintf("↓ %d more · j/k scroll", below+1))
		}
		return view
	}
	start := max(0, m.agentCursor-rows+1)
	return lines[min(start, len(lines)):]
}

func (m Model) agentPanelKey(key string) (Model, tea.Cmd, bool) {
	if m.agentDelete != "" {
		switch key {
		case "y":
			name, harness, dir := m.agentDelete, m.agentHarness(), m.boardDir
			m.agentDelete = ""
			return m, func() tea.Msg { return agentsEditedMsg{agents.Delete(dir, harness, name)} }, true
		case "n", "esc":
			m.agentDelete = ""
		}
		return m, nil, true
	}
	switch key {
	case "j", "down", "k", "up", "pgdown", "ctrl+d", "pgup", "ctrl+u", "g", "G":
		if m.agentDetail { // the open detail scrolls its instructions
			total := len(m.agentStripLines(max(1, m.width-4)))
			m.detailScroll = min(max(0, total-max(1, m.height-4)), max(0, m.detailScroll+map[string]int{"j": 1, "down": 1, "k": -1, "up": -1, "pgdown": m.height / 2, "ctrl+d": m.height / 2, "pgup": -m.height / 2, "ctrl+u": -m.height / 2, "g": -1 << 20, "G": 1 << 20}[key]))
		} else if key == "j" || key == "down" {
			m.agentCursor = min(max(0, len(m.agents)-1), m.agentCursor+1)
		} else if key == "k" || key == "up" {
			m.agentCursor = max(0, m.agentCursor-1)
		}
	case "enter":
		m.agentDetail, m.detailScroll = !m.agentDetail, 0
	case "a":
		m.taskForm, m.taskInput = "agent-new", ""
	case "m", "e", "x", "p":
		a, ok := m.selectedAgent()
		if !ok {
			return m, nil, true
		}
		switch {
		case (key == "x" || key == "m" || key == "e" || key == "p") && agentReadOnly(a):
			m.taskNotice = "! " + a.Name + " is " + a.Source + ": read-only · copy it to the repo first"
		case key == "p":
			return m.pickAgentTier(a), nil, true
		case key == "m" && a.Tier != "":
			m.taskNotice = "! " + a.Name + " runs on tier " + a.Tier + ": pick p to change the tier; its harness, model and effort come from routing.yaml"
		case key == "m":
			m.taskForm, m.taskInput = "agent-model", a.Model
		case key == "x":
			m.agentDelete = a.Name
		case key == "e":
			edited, err := agents.EnsureFile(m.boardDir, m.agentHarness(), a)
			if err != nil {
				m.taskNotice = "! " + err.Error()
				return m, nil, true
			}
			return m, editFile(m.tmuxPane, edited.Path, func() tea.Msg { return agentsEditedMsg{} }), true
		}
	default:
		return m, nil, false
	}
	return m, nil, true
}

// handleAgentForm takes the text for "m" (model) and "a" (new agent name).
func (m Model) handleAgentForm(key tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch key.Type {
	case tea.KeyEsc:
		m.taskForm = ""
	case tea.KeyBackspace, tea.KeyDelete, tea.KeyRunes, tea.KeySpace:
		m.taskInput, _ = editText(m.taskInput, key)
	case tea.KeyEnter:
		input, form := strings.TrimSpace(m.taskInput), m.taskForm
		m.taskForm = ""
		if form == "agent-model" {
			a, ok := m.selectedAgent()
			if !ok {
				return m, nil
			}
			a.Model = input
			if err := agents.Save(m.boardDir, m.agentHarness(), a); err != nil {
				m.taskNotice = "! " + err.Error()
				return m, nil
			}
			m = m.loadAgents()
			m.taskNotice = "✓ Model saved · applies to new panes"
			return m, nil
		}
		harness := roles.Harness(m.agentHarness())
		if strings.TrimSpace(input) == "" {
			m.taskNotice = "! agent name required"
			return m, nil
		}
		if _, exists := agents.Find(m.boardDir, m.agentHarness(), input); exists {
			m.taskNotice = "! agent " + input + " already exists"
			return m, nil
		}
		a := agents.Agent{Name: input, Harness: harness, Source: "board"}
		created, err := agents.EnsureFile(m.boardDir, m.agentHarness(), a)
		if err != nil {
			m.taskNotice = "! " + err.Error()
			return m, nil
		}
		m = m.loadAgents()
		return m, editFile(m.tmuxPane, created.Path, func() tea.Msg { return agentsEditedMsg{} })
	}
	return m, nil
}

func (m Model) selectedAgentName() string {
	if a, ok := m.selectedAgent(); ok {
		return a.Name
	}
	return ""
}

// agentDefsKey is the Agents card's Definitions tab: t swaps back to Running;
// esc closes an open detail, else goes back to Running; q closes an open detail,
// else quits (global). The rest is the agent panel (agentPanelKey).
func (m Model) agentDefsKey(key string) (Model, tea.Cmd, bool) {
	if m.agentDelete == "" {
		switch key {
		case "t":
			m.agentsOpen, m.agentDetail = false, false
			return m, nil, true
		case "esc", "q":
			if m.agentDetail {
				m.agentDetail = false
				return m, nil, true
			}
			if key == "esc" {
				m.agentsOpen = false
				return m, nil, true
			}
		}
	}
	return m.agentPanelKey(key)
}

func (m Model) agentDefsHints() []hint {
	if m.agentDetail { // the detail replaces the list: the way back is the first hint
		return []hint{
			{"esc", "back", "esc", "back to the agent list"}, {"m", "model", "m", "model (new panes only)"}, {"p", "tier", "p", "pick a tier (routing.yaml)"}, {"e", "edit", "e", "edit instructions in $EDITOR"},
			{"", "", "j k ↑ ↓", "scroll the instructions"}, {"", "", "t", "back to Running"},
		}
	}
	return []hint{
		{"t", "running", "t", "back to the running agents"}, {"enter", "detail", "enter", "show detail"}, {"m", "model", "m", "model (new panes only)"}, {"p", "tier", "p", "pick a tier (routing.yaml)"}, {"a", "add", "a", "new agent"},
		{"Tab", "focus", "", ""}, {"", "", "j k ↑ ↓", "select agent"}, {"", "", "e", "edit instructions in $EDITOR"}, {"", "", "x", "delete agent (y/n confirm)"}, {"", "", "esc", "back to Running"},
	}
}
