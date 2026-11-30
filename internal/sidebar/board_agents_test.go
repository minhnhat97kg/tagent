package sidebar

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"tagent/internal/agents"
	"tagent/internal/quota"
	"tagent/internal/routing"

	"github.com/charmbracelet/x/ansi"
)

func agentsTestDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, "xdg"))
	os.MkdirAll(filepath.Join(dir, ".tasks"), 0755)
	os.WriteFile(filepath.Join(dir, ".tasks", "board.yaml"), []byte("# keep me\nroles:\n  planner: {agent: pi, model: old}\n  reviewer: {agent: claude}\nstatuses:\n  - {id: todo, next: [plan]}\n  - {id: plan, role: planner, next: [done, blocked]}\n  - {id: blocked}\n  - {id: done}\n"), 0644)
	os.MkdirAll(filepath.Dir(routing.Path()), 0755)
	os.WriteFile(routing.Path(), []byte("tiers:\n  balance: [\"claude:sonnet\"]\n  fast: [\"claude:haiku\"]\n"), 0644)
	return dir
}

// defsModel is the dashboard with the Agents card's Definitions tab open (t).
func defsModel(t *testing.T, dir string) Model {
	t.Helper()
	m := Model{dashboard: true, focus: cardAgents, boardDir: dir, width: 140, height: 40, theme: DefaultTheme(), icons: DefaultIcons()}
	m, _ = boardPress(m, "t")
	return m
}

func TestAgentsPanelOpensAndListsRoles(t *testing.T) {
	dir := agentsTestDir(t)
	m := defsModel(t, dir)
	if !m.agentsOpen || m.focus != cardAgents || len(m.agents) != 2 {
		t.Fatalf("definitions not open: %+v", m.agents)
	}
	if !strings.Contains(strings.Join(m.agentStripLines(80), "\n"), "planner") {
		t.Fatal("planner not listed")
	}
	m, _ = boardPress(m, "j")
	m, _ = boardPress(m, "enter")
	if !m.agentDetail {
		t.Fatal("enter did not show detail")
	}
	m, _ = boardPress(m, "esc")
	if m.agentDetail || !m.agentsOpen {
		t.Fatal("esc did not close the detail and keep the tab")
	}
	m, _ = boardPress(m, "t")
	if m.agentsOpen {
		t.Fatal("t did not swap back to Running")
	}
	if _, _, handled := (Model{dashboard: true, focus: cardAgents, boardDir: dir}).boardKey("o"); handled {
		t.Fatal("o must stay the global expand key")
	}
}

// The Now row names the candidate dispatch would pick, so a candidate out of quota is skipped.
func TestAgentsTierNowSkipsExhaustedCandidate(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	os.MkdirAll(filepath.Dir(routing.Path()), 0755)
	if err := os.WriteFile(routing.Path(), []byte("tiers:\n  fast: [\"claude:haiku\", \"pi:openai-codex/gpt-6-luna\"]\n"), 0644); err != nil {
		t.Fatal(err)
	}
	used := 95.0
	reset := []byte(`"` + time.Now().Add(time.Hour).UTC().Format(time.RFC3339) + `"`)
	old := quotaGet
	quotaGet = func() quota.Snapshot {
		return quota.Snapshot{Claude: quota.Provider{Five: quota.Window{Used: &used, Reset: reset}}}
	}
	t.Cleanup(func() { quotaGet = old })
	got := tierNow([]agents.Agent{{Name: "dev", Tier: "fast"}})["fast"]
	if !strings.HasPrefix(got, "pi:openai-codex/gpt-6-luna") || !strings.Contains(got, "claude:haiku") {
		t.Fatalf("now = %q; want the codex candidate with the exhausted claude candidate as its reason", got)
	}
}

// The model key is gone: m opens no form and saves nothing.
func TestAgentsPanelNoModelKey(t *testing.T) {
	dir := agentsTestDir(t)
	before, _ := os.ReadFile(filepath.Join(dir, ".tasks", "board.yaml"))
	m, _ := boardPress(defsModel(t, dir), "m")
	if m.taskForm != "" {
		t.Fatalf("m opened form %q", m.taskForm)
	}
	after, _ := os.ReadFile(filepath.Join(dir, ".tasks", "board.yaml"))
	if string(after) != string(before) {
		t.Fatalf("m changed board:\n%s", after)
	}
}

func TestAgentsPanelDeleteNeedsConfirm(t *testing.T) {
	dir := agentsTestDir(t)
	m, _ := boardPress(defsModel(t, dir), "x")
	if m.agentDelete != "planner" {
		t.Fatal("no confirm")
	}
	if !strings.Contains(m.dashboardView(), "Delete agent planner? y / n") {
		t.Fatal("no delete prompt on screen")
	}
	m, _ = boardPress(m, "n")
	if m.agentDelete != "" {
		t.Fatal("n did not cancel")
	}
	m, _ = boardPress(m, "x")
	m, _ = boardPress(m, "y")
	if m.agentDelete != "" {
		t.Fatal("y did not clear confirm")
	}
}

func TestAgentsPanelEditCreatesFileForBoardRole(t *testing.T) {
	dir := agentsTestDir(t)
	m := defsModel(t, dir)
	m.tmuxPane = "%0"
	m, _ = boardPress(m, "j")
	m, cmd := boardPress(m, "e")
	if cmd == nil {
		t.Fatalf("no editor: %q", m.taskNotice)
	}
	path := filepath.Join(dir, ".tasks", "agents", "reviewer.md")
	if b, err := os.ReadFile(path); err != nil || strings.HasPrefix(string(b), "---") {
		t.Fatalf("file not created: %v %q", err, b)
	}
	m, _ = boardPress(m, "k")
	m, cmd = boardPress(m, "e")
	if cmd == nil {
		t.Fatalf("pi edit: %q", m.taskNotice)
	}
	if _, err := os.Stat(filepath.Join(dir, ".tasks", "agents", "planner.md")); err != nil {
		t.Fatalf("pi file not created: %v", err)
	}
}

func TestAgentStripRowsAreSimple(t *testing.T) {
	m := defsModel(t, agentsTestDir(t))
	rows := ansi.Strip(strings.Join(m.agentStripLines(80), "\n"))
	if !strings.Contains(rows, "planner") || !strings.Contains(rows, "pi      old") || strings.Contains(rows, "board") {
		t.Fatalf("rows:\n%s", rows)
	}
	m.agentDetail = true
	dt := ansi.Strip(strings.Join(m.agentStripLines(80), "\n"))
	if strings.Contains(dt, "path") || strings.Contains(dt, "new panes") || !strings.Contains(dt, "Harness") || !strings.Contains(dt, "Used by") {
		t.Fatalf("detail:\n%s", dt)
	}
}

// TestAgentsDetailHintsOfferBack covers ticket 44: the basic-info view opened
// with Enter must advertise the key that closes it, in the footer hint line and
// in the ? help section of the pane that owns it, and that key must restore the
// list with the same row selected.
func TestAgentsDetailHintsOfferBack(t *testing.T) {
	m := defsModel(t, agentsTestDir(t))
	m, _ = boardPress(m, "j") // second agent, so "same row selected" means something
	selected := m.agentCursor
	m, _ = boardPress(m, "enter")
	if !m.agentDetail {
		t.Fatal("enter did not open the detail")
	}
	if foot := ansi.Strip(m.footerHints()); !strings.Contains(foot, "esc") {
		t.Errorf("footer while detail is open has no back key: %q", foot)
	}
	var help []string
	for _, kv := range m.paneSection(m.focused()).keys {
		help = append(help, kv[0]+" "+kv[1])
	}
	if !slices.ContainsFunc(help, func(row string) bool {
		return strings.HasPrefix(row, "esc") && strings.Contains(row, "back") && strings.Contains(row, "list")
	}) {
		t.Errorf("? help while detail is open has no esc back-to-list row: %q", help)
	}
	m, _ = boardPress(m, "esc")
	if m.agentDetail {
		t.Fatal("esc did not close the detail")
	}
	if m.agentCursor != selected {
		t.Fatalf("esc changed the selection: %d, want %d", m.agentCursor, selected)
	}
	lines := m.agentStripLines(100)
	if strings.Contains(ansi.Strip(strings.Join(lines, "\n")), "Harness") {
		t.Fatal("esc did not restore the list")
	}
	if selected >= len(lines) || !strings.Contains(ansi.Strip(lines[selected]), "❯") {
		t.Errorf("row %d is not the marked one: %q", selected, lines)
	}
}

// TestAgentsDetailUsesFullPane covers ticket 52: the agent detail replaces the
// list, so on a short terminal it must take the whole pane, not stay squeezed
// into the list-sized card.
func TestAgentsDetailUsesFullPane(t *testing.T) {
	m := defsModel(t, agentsTestDir(t))
	m.width, m.height = 100, 12
	m, _ = boardPress(m, "enter")
	if view := ansi.Strip(m.dashboardView()); !strings.Contains(view, "Live") {
		t.Fatalf("detail is cut off on a short pane:\n%s", view)
	}
}

// p moves a role through the tiers in routing.yaml; a role with no tier starts on the default tier.
func TestAgentsPanelPickTierSavesBoard(t *testing.T) {
	dir := agentsTestDir(t)
	m, _ := boardPress(defsModel(t, dir), "p")
	b, _ := os.ReadFile(filepath.Join(dir, ".tasks", "board.yaml"))
	if !strings.Contains(string(b), "tier: fast") || strings.Contains(string(b), "agent: pi") || strings.Contains(string(b), "model: old") {
		t.Fatalf("tier pick:\n%s", b)
	}
	if !strings.Contains(m.taskNotice, "runs on tier fast") || !strings.Contains(m.taskNotice, "claude:haiku") {
		t.Fatalf("notice %q", m.taskNotice)
	}
	m, _ = boardPress(m, "enter")
	if detail := strings.Join(m.agentStripLines(120), "\n"); !strings.Contains(detail, "claude:haiku") {
		t.Fatalf("detail does not name the candidate picked now:\n%s", detail)
	}
	m, _ = boardPress(m, "p")
	b, _ = os.ReadFile(filepath.Join(dir, ".tasks", "board.yaml"))
	if !strings.Contains(string(b), "tier: balance") {
		t.Fatalf("second p did not move to the next tier:\n%s", b)
	}
}

// a new role from the panel takes the default tier, not a harness.
func TestAgentsPanelNewRoleDefaultTier(t *testing.T) {
	dir := agentsTestDir(t)
	m := defsModel(t, dir)
	m, _ = boardPress(m, "a")
	if m.taskForm != "agent-new" {
		t.Fatalf("a opened %q", m.taskForm)
	}
	for _, r := range "writer" {
		m, _ = boardPress(m, string(r))
	}
	boardPress(m, "enter")
	found := false
	for _, x := range agents.List(dir, "", nil) {
		if x.Name == "writer" {
			found = true
			if x.Tier != "fast" || x.Harness != "" || x.Model != "" {
				t.Fatalf("new role %+v", x)
			}
		}
	}
	if !found {
		t.Fatal("new role not listed")
	}
}

// p on a legacy role that carries mcp refuses the tier with the reason and the fix, and board.yaml stays unchanged.
func TestAgentsPanelPickTierRefusesLegacyContext(t *testing.T) {
	dir := agentsTestDir(t)
	path := filepath.Join(dir, ".tasks", "board.yaml")
	os.WriteFile(path, []byte("roles:\n  reviewer: {agent: claude, mcp: [tagent]}\nstatuses:\n  - {id: todo}\n"), 0644)
	before, _ := os.ReadFile(path)
	m, _ := boardPress(defsModel(t, dir), "p")
	after, _ := os.ReadFile(path)
	if string(after) != string(before) {
		t.Fatalf("refused tier pick changed board.yaml:\n%s", after)
	}
	if !strings.Contains(m.taskNotice, "remove those from the role first") || !strings.Contains(m.taskNotice, "skills, mcp, tools, allow or deny") {
		t.Fatalf("notice %q", m.taskNotice)
	}
}
