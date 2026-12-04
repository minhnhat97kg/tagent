package sidebar

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"tagent/internal/tasks"
	"tagent/internal/tmux"
	"tagent/internal/workflow"
)

type boardConfigMsg struct {
	config tasks.BoardConfig
	err    error
}

func (m Model) boardContext() Model {
	oldDir := m.boardDir
	m.boardDir = m.repoDir
	if m.standalone && m.launchDir != "" {
		m.boardDir = m.launchDir
	}
	if m.boardDir == "" {
		if id, ok := paneIDAt(m.rows, m.cursor); ok {
			if p, found := paneInfoByID(m.sessions, id); found {
				m.boardDir = p.Path
			}
		}
	}
	if m.boardDir == "" {
		m.boardDir, _ = os.Getwd()
	}
	if m.notesScope == "" || oldDir != "" && oldDir != m.boardDir || m.standalone && m.notesScope != tasks.Scope(m.boardDir) {
		m.notesScope = tasks.Scope(m.boardDir)
		m.notes = tasks.List(m.notesScope)
		m.boardHistory, _ = tasks.ReadEvents(m.notesScope, 0)
		m.attachmentsKey = ""
	}
	m.boardConfig = tasks.BoardConfig{}
	cfg, err := tasks.LoadBoardConfig(m.boardDir)
	if err != nil {
		m.taskNotice = "! Board config: " + err.Error()
	} else {
		m.boardConfig = cfg
		m.taskNotice = boardProblemNotice(m.boardDir, cfg, m.taskNotice)
	}
	m.setWorkflows(workflow.List(tasks.MainRoot(m.boardDir)))
	m.taskCursor = max(0, min(m.taskCursor, len(m.notes)-1))
	return m
}

// boardProblemNotice is the first thing wrong with the board or its workflows
// as a "!" notice (plus how many more), or current when all is well.
func boardProblemNotice(dir string, cfg tasks.BoardConfig, current string) string {
	problems := tasks.CheckBoard(dir, cfg)
	if len(problems) == 0 {
		return current
	}
	if len(problems) > 1 {
		return fmt.Sprintf("! %s (+%d more)", problems[0], len(problems)-1)
	}
	return "! " + problems[0]
}

func reloadBoardConfig(dir string, editorErr error) boardConfigMsg {
	cfg, err := tasks.LoadBoardConfig(dir)
	if err == nil {
		err = editorErr
	}
	return boardConfigMsg{cfg, err}
}

func boardConfigEditor(dir string) (*exec.Cmd, error) {
	path := tasks.BoardConfigPath(dir)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err == nil {
		_, err = f.WriteString(tasks.BoardExample)
		closeErr := f.Close()
		if err == nil {
			err = closeErr
		}
	} else if os.IsExist(err) {
		err = nil
	}
	if err != nil {
		return nil, err
	}
	editor := os.Getenv("EDITOR")
	if editor == "" {
		editor = "vi"
	}
	cmd := exec.Command("sh", "-c", editor+` "$1"`, "sh", path)
	cmd.Dir = dir
	return cmd, nil
}

// editBoardConfig opens the YAML in a tmux popup over the pane (works in the
// sidebar and shared dashboards, where ExecProcess cannot take the screen).
func editBoardConfig(dir, pane string) tea.Cmd {
	cmd, err := boardConfigEditor(dir)
	if err != nil {
		return func() tea.Msg { return boardConfigMsg{err: err} }
	}
	if pane == "" {
		return tea.ExecProcess(cmd, func(err error) tea.Msg { return reloadBoardConfig(dir, err) })
	}
	return func() tea.Msg {
		script := "cd " + shellQuote(dir) + " && sh -c " + shellQuote(cmd.Args[2]) + " sh " + shellQuote(cmd.Args[4])
		tmux.RunTmux("display-popup", "-E", "-w", "90%", "-h", "90%", "-t", pane, script)
		return reloadBoardConfig(dir, nil)
	}
}

// boardConfigMaxScroll is the last scroll position of the config view.
func (m Model) boardConfigMaxScroll() int {
	return max(0, len(m.boardConfigLines(m.width-4))-max(0, m.height-4))
}

// boardConfigLines is the read-only config summary (B): the same
// tasks.BoardSummary the web config page renders.
func (m Model) boardConfigLines(width int) []string {
	sum := m.boardConfig.Summary()
	dim := m.boardStyle(m.theme.TextMuted)
	title := m.boardStyle(m.theme.TextPrimary).Bold(true)
	flow := sum.DefaultWorkflow
	if flow == "" {
		flow = "none (pick one when starting a ticket)"
	}
	lines := []string{
		boardFit(title.Render("Default workflow")+"  "+dim.Render(flow), width),
		boardFit(dim.Render(fmt.Sprintf("%d roles · %d triggers · lanes: todo, in progress, blocked, done", len(sum.Roles), len(sum.Triggers))), width),
		"", title.Render("Roles"),
	}
	if len(sum.Roles) == 0 {
		lines = append(lines, dim.Render("  none"))
	}
	for _, r := range sum.Roles {
		info := strings.TrimSpace(r.Agent + " " + r.Model)
		if r.Tier != "" {
			info = "tier " + r.Tier
		}
		if r.Effort != "" {
			info += " · effort " + r.Effort
		}
		if r.FreshAfter != nil {
			info += fmt.Sprintf(" · fresh after %d", *r.FreshAfter)
		}
		lines = append(lines, boardFit("  "+title.Render(r.Name)+"  "+dim.Render(info), width))
	}
	lines = append(lines, "", title.Render("Triggers"))
	if len(sum.Triggers) == 0 {
		lines = append(lines, dim.Render("  none"))
	}
	for _, t := range sum.Triggers {
		line := "  on " + t.On
		if t.When != "" {
			line += " " + t.When
		}
		line += " ▸ agent " + t.Agent
		lines = append(lines, boardFit(dim.Render(line), width))
	}
	lines = append(lines, "", dim.Render(fmt.Sprintf("max_fires_per_hour: %d · run: commands execute locally · E edit", sum.MaxFiresPerHour)))
	return lines
}
