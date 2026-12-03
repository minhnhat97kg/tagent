package configui

import (
	"crypto/sha256"
	"encoding/hex"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"tagent/internal/config"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"

	"tagent/internal/tasks"
)

// boardDraft is the copy of .tasks/board.yaml open in $EDITOR. The saved file
// is only written once the draft parses. A draft that fails is kept in the
// temp dir, so quitting does not lose it and the next `e` reopens it.
type boardDraft struct {
	dir  string // project root the board belongs to
	file string // the draft
}

type boardEditedMsg struct{ err error }

// draftPath is the draft for one project, in the temp dir. The name is a hash
// of the full path, so two projects never share a draft.
func draftPath(dir string) string {
	sum := sha256.Sum256([]byte(dir))
	return filepath.Join(os.TempDir(), "tagent-board-"+hex.EncodeToString(sum[:8])+".yaml")
}

// editBoard opens the draft in $EDITOR. A draft kept from a rejected edit is
// reopened; otherwise a fresh copy of the saved file is made.
func (m uiModel) editBoard() (uiModel, tea.Cmd) {
	dir := tasks.MainRoot(workDir())
	file := draftPath(dir)
	if _, err := os.Stat(file); os.IsNotExist(err) {
		b, err := os.ReadFile(tasks.BoardConfigPath(dir))
		if os.IsNotExist(err) {
			b = []byte(tasks.BoardExample) // the first save creates the file
		} else if err != nil {
			m.ed.SetFlash(err.Error(), true)
			return m, nil
		}
		if err := os.WriteFile(file, b, 0o600); err != nil {
			m.ed.SetFlash(err.Error(), true)
			return m, nil
		}
	}
	m.board = boardDraft{dir: dir, file: file}
	editor := os.Getenv("EDITOR")
	if editor == "" {
		editor = "vi"
	}
	cmd := exec.Command("sh", "-c", editor+` "$1"`, "sh", file) // $EDITOR may carry arguments
	return m, tea.ExecProcess(cmd, func(err error) tea.Msg { return boardEditedMsg{err: err} })
}

// finishBoard saves the draft when it is valid and keeps it when it is not.
func (m uiModel) finishBoard(msg boardEditedMsg) uiModel {
	if msg.err != nil {
		m.ed.SetFlash("editor: "+msg.err.Error(), true)
		return m
	}
	b, err := os.ReadFile(m.board.file)
	if err == nil {
		err = tasks.SaveBoardConfig(m.board.dir, b)
	}
	if err != nil {
		m.ed.SetFlash("board.yaml not saved, press e to edit again: "+err.Error(), true)
		return m
	}
	m.ed.SetFlash("saved · "+tasks.BoardConfigPath(m.board.dir), false)
	os.Remove(m.board.file)
	m.board = boardDraft{}
	return m
}

func workDir() string { cwd, _ := os.Getwd(); return cwd }

// boardField is one value on the Board tab: its board.yaml path, the effective
// value, and the default shown beside it.
type boardField struct {
	Group   string
	Path    []string
	Value   string
	Default string
}

// boardHelp says what a key does; it is shown for the selected value.
var boardHelp = map[string]string{
	"max_fires_per_hour": "task fires allowed per hour; 0 = no limit",
	"default_workflow":   "workflow for tasks that do not name one; empty clears it",
	"tier":               "harness and model come from routing.yaml; empty clears it",
	"max_instances":      "panes this role may run at once; 0 = no limit",
	"fresh_after":        "start a fresh pane after this many tickets; empty clears it",
}

// boardFields lists the Board tab's values: the limits and default workflow,
// then each role's tier, max_instances and fresh_after. Keys that are absent
// show their default. A file that does not load still lists the defaults.
func boardFields(dir string) ([]boardField, error) {
	c, err := tasks.LoadBoardConfig(dir)
	if err != nil {
		c, _ = tasks.ParseBoardConfigFor(dir, nil)
	}
	fs := []boardField{
		{Group: "Limits", Path: []string{"max_fires_per_hour"}, Value: strconv.Itoa(c.MaxFiresPerHour), Default: strconv.Itoa(tasks.DefaultMaxFiresPerHour)},
		{Group: "Workflow", Path: []string{"default_workflow"}, Value: c.DefaultWorkflow, Default: "none"},
	}
	for _, name := range slices.Sorted(maps.Keys(c.Roles)) {
		r := c.Roles[name]
		fresh := ""
		if r.FreshAfter != nil {
			fresh = strconv.Itoa(*r.FreshAfter)
		}
		g := "Role " + name
		fs = append(fs,
			boardField{Group: g, Path: []string{"roles", name, "tier"}, Value: r.Tier, Default: "none"},
			boardField{Group: g, Path: []string{"roles", name, "max_instances"}, Value: strconv.Itoa(r.MaxInstances), Default: "0"},
			boardField{Group: g, Path: []string{"roles", name, "fresh_after"}, Value: fresh, Default: "none"})
	}
	return fs, err
}

func (m uiModel) boardRows() []boardField {
	fs, _ := boardFields(tasks.MainRoot(workDir()))
	return fs
}

// boardRow is the selected Board tab value, if there is one.
func (m uiModel) boardRow() (boardField, bool) {
	fs := m.boardRows()
	if len(fs) == 0 {
		return boardField{}, false
	}
	return fs[min(m.bcur, len(fs)-1)], true
}

// boardEdit opens the selected value for typing.
func (m uiModel) boardEdit() (uiModel, tea.Cmd) {
	f, ok := m.boardRow()
	if !ok {
		return m, nil
	}
	m.bedit = true
	m.ed.SetFlash("", false)
	m.binput = textinput.New()
	m.binput.CharLimit = 200
	m.binput.Width = max(10, m.width-30)
	m.binput.SetValue(f.Value)
	m.binput.CursorEnd()
	return m, m.binput.Focus()
}

// boardKey handles keys while a Board tab value is being typed.
func (m uiModel) boardKey(msg tea.KeyMsg) (uiModel, tea.Cmd) {
	switch msg.String() {
	case "esc":
		m.bedit = false
		m.binput.Blur()
		return m, nil
	case "enter":
		m.bedit = false
		m.binput.Blur()
		if f, ok := m.boardRow(); ok {
			m = m.boardApply(f, strings.TrimSpace(m.binput.Value()))
		}
		return m, nil
	}
	var cmd tea.Cmd
	m.binput, cmd = m.binput.Update(msg)
	return m, cmd
}

// boardApply saves one value. SetBoardField validates the whole file first, so
// a rejected value leaves board.yaml as it was and the error names its line.
func (m uiModel) boardApply(f boardField, value string) uiModel {
	if err := tasks.SetBoardField(tasks.MainRoot(workDir()), f.Path, value); err != nil {
		m.ed.SetFlash("not saved: "+err.Error(), true)
		return m
	}
	m.ed.SetFlash("saved · "+strings.Join(f.Path, ".")+" = "+config.Display(value), false)
	return m
}
