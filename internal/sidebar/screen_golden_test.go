package sidebar

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"tagent/internal/tasks"
)

// TestScreenGolden pins the screens layout.golden does not reach: contextual and
// full help, the task forms, the narrow and horizontal list, the board config,
// the agent detail and the ticket drawer beside the tickets. UPDATE_GOLDEN=1
// rewrites testdata/screen.golden.
func TestScreenGolden(t *testing.T) {
	var b strings.Builder
	emit := func(name string, m Model) {
		m.resizeViewport()
		fmt.Fprintf(&b, "=== %s %dx%d\n%s\n", name, m.width, m.height, ansi.Strip(m.View()))
	}
	for _, s := range [][2]int{{60, 30}, {130, 45}} {
		m := dashSample()
		m.width, m.height = s[0], s[1]
		m.helpOpen = true
		emit("help", m)
		m.helpOpen, m.helpAll = true, true
		emit("help all", m)
		m.helpAll = false
		m.focus = cardAgents
		m.dashboard = true
		emit("help agents", m)
	}
	for _, s := range [][2]int{{60, 30}, {130, 45}} {
		for _, form := range []string{"i", "attach"} {
			m := boardTestModel()
			m.width, m.height, m.taskForm = s[0], s[1], form
			m.taskInput = "draft text"
			emit("form "+form, m)
		}
	}
	// The list cases drop the companion: its sleep frames (Z) are clock-driven.
	for _, s := range [][2]int{{40, 30}, {60, 30}} { // narrow sidebar list
		m := dashSample()
		m.avatar = AvatarConfig{Character: "off"}
		m.dashboard = false
		m.width, m.height = s[0], s[1]
		emit("narrow list", m)
	}
	m := dashSample() // horizontal list
	m.avatar = AvatarConfig{Character: "off"}
	m.dashboard = false
	m.width, m.height = 100, 30
	emit("horizontal list", m)
	for _, s := range [][2]int{{60, 30}, {100, 30}, {130, 45}} {
		m := boardTestModel()
		m.width, m.height = s[0], s[1]
		m.boardFlow, m.boardConfigView = true, true
		m.boardConfig.Columns = tasks.DefaultColumns()
		emit("board config", m)
	}
	for _, s := range [][2]int{{60, 30}, {130, 45}} {
		m := dashSample()
		m.width, m.height = s[0], s[1]
		m.focus, m.agentsOpen, m.agentDetail = cardAgents, true, true
		emit("agent detail", m)
	}
	for _, s := range [][2]int{{60, 30}, {100, 30}, {160, 40}} { // the drawer beside the tickets from 100 columns
		m := boardTestModel()
		m.width, m.height, m.boardDrawer = s[0], s[1], true
		emit("task detail", m)
	}
	out := meterRe.ReplaceAllString(brailleRe.ReplaceAllString(b.String(), "~"), "~ ")
	path := filepath.Join("testdata", "screen.golden")
	if os.Getenv("UPDATE_GOLDEN") != "" {
		os.MkdirAll("testdata", 0o755)
		os.WriteFile(path, []byte(out), 0o644)
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(want) != out {
		got := filepath.Join(os.TempDir(), "screen.got")
		os.WriteFile(got, []byte(out), 0o644)
		t.Fatalf("screens differ from %s: diff it against %s", path, got)
	}
}
