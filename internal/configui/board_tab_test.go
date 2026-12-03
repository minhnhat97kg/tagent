package configui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"tagent/internal/tasks"
)

func pressKey(t *testing.T, m uiModel, key tea.KeyMsg) uiModel {
	t.Helper()
	next, _ := m.Update(key)
	return next.(uiModel)
}

// enter on a Board tab value edits it inline; enter saves it to board.yaml.
// A rejected value keeps the file and flashes the error with its line.
func TestBoardTabEditField(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	if err := tasks.SaveBoardConfig(dir, []byte("max_fires_per_hour: 20\n")); err != nil {
		t.Fatal(err)
	}
	m := uiModel{ed: NewEditor(), width: 80, height: 40, tab: tabBoard}
	m = pressKey(t, m, tea.KeyMsg{Type: tea.KeyEnter})
	if !m.bedit {
		t.Fatal("enter did not start editing max_fires_per_hour")
	}
	m.binput.SetValue("9")
	m = pressKey(t, m, tea.KeyMsg{Type: tea.KeyEnter})
	if c, _ := tasks.LoadBoardConfig(dir); c.MaxFiresPerHour != 9 {
		t.Fatalf("saved max_fires = %d, want 9", c.MaxFiresPerHour)
	}
	if msg, bad := m.ed.Flash(); bad || !strings.Contains(msg, "max_fires_per_hour") {
		t.Fatalf("flash after save: %q bad=%v", msg, bad)
	}

	// j moves to the next value; default_workflow names a workflow that does not exist.
	m = pressKey(t, m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("j")})
	m = pressKey(t, m, tea.KeyMsg{Type: tea.KeyEnter})
	m.binput.SetValue("nope")
	m = pressKey(t, m, tea.KeyMsg{Type: tea.KeyEnter})
	msg, bad := m.ed.Flash()
	if !bad || !strings.Contains(msg, "not saved") || !strings.Contains(msg, "line") {
		t.Fatalf("rejected value flash: %q bad=%v", msg, bad)
	}
	if c, _ := tasks.LoadBoardConfig(dir); c.MaxFiresPerHour != 9 || c.DefaultWorkflow != "" {
		t.Fatalf("rejected value changed board.yaml: %+v", c)
	}
}

// A file that cannot be written flashes an error; the TUI keeps running and
// board.yaml is untouched.
func TestBoardTabSaveError(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	dir := t.TempDir()
	t.Chdir(dir)
	if err := tasks.SaveBoardConfig(dir, []byte("max_fires_per_hour: 20\n")); err != nil {
		t.Fatal(err)
	}
	tasksDir := filepath.Dir(tasks.BoardConfigPath(dir))
	if err := os.Chmod(tasksDir, 0o500); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(tasksDir, 0o700)
	m := uiModel{ed: NewEditor(), width: 80, height: 40, tab: tabBoard}
	m = pressKey(t, m, tea.KeyMsg{Type: tea.KeyEnter})
	m.binput.SetValue("5")
	m = pressKey(t, m, tea.KeyMsg{Type: tea.KeyEnter})
	if msg, bad := m.ed.Flash(); !bad || !strings.Contains(msg, "not saved") {
		t.Fatalf("write failure flash: %q bad=%v", msg, bad)
	}
	if c, _ := tasks.LoadBoardConfig(dir); c.MaxFiresPerHour != 20 {
		t.Fatalf("file changed on failed write: %d", c.MaxFiresPerHour)
	}
}

// The Board tab lists every editable value with its default and the help for the selected one.
func TestBoardTabView(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	if err := tasks.SaveBoardConfig(dir, []byte("roles:\n  planner: {tier: fast}\n")); err != nil {
		t.Fatal(err)
	}
	m := uiModel{ed: NewEditor(), width: 100, height: 40, tab: tabBoard}
	view := m.View()
	for _, want := range []string{"max_fires_per_hour", "default 20", "tier", "fast", "max_instances", "default 0", "fresh_after", "task fires allowed per hour"} {
		if !strings.Contains(view, want) {
			t.Fatalf("view missing %q", want)
		}
	}
}
