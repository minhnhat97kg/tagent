package agents

import (
	"os"
	"strings"
	"testing"

	"tagent/internal/routing"
	"tagent/internal/tasks"
)

// A tier role takes no skills, mcp or tools: the board rule refuses them, so Save does too.
func TestSaveRefusesContextOnTierRole(t *testing.T) {
	dir := setup(t)
	mcp := []string{"tagent"}
	before := board(t, dir)
	err := Save(dir, "", Agent{Name: "reviewer", Tier: "fast", Source: "board", ContextSet: true, RoleContext: tasks.RoleContext{MCP: &mcp}})
	if err == nil {
		t.Fatal("context on a tier role was saved")
	}
	if board(t, dir) != before {
		t.Fatal("refused save changed board.yaml")
	}
}

func TestSaveDefaultTier(t *testing.T) {
	dir := setup(t)
	if err := Save(dir, "", Agent{Name: "reviewer", Source: "board"}); err != nil {
		t.Fatal(err)
	}
	a := byName(List(dir, "", nil))["reviewer"]
	if a.Tier != "fast" || a.Harness != "" || a.Model != "" || a.Effort != "" || len(a.Deprecated) != 0 {
		t.Fatalf("default tier role %+v", a)
	}
	if strings.Contains(board(t, dir), "agent: claude") {
		t.Fatal("legacy agent key kept")
	}
	// A save that names no tier keeps the role's current one.
	if err := Save(dir, "", Agent{Name: "reviewer", Tier: "balance", Source: "board"}); err != nil {
		t.Fatal(err)
	}
	if err := Save(dir, "", Agent{Name: "reviewer", Source: "board", Instructions: "Review it."}); err != nil {
		t.Fatal(err)
	}
	if got := byName(List(dir, "", nil))["reviewer"]; got.Tier != "balance" {
		t.Fatalf("tier reset to %q", got.Tier)
	}
}

func TestSaveNoTiersErrors(t *testing.T) {
	dir := setup(t)
	if err := os.WriteFile(routing.Path(), []byte("tiers: {}\n"), 0644); err != nil {
		t.Fatal(err)
	}
	before := board(t, dir)
	if err := Save(dir, "", Agent{Name: "reviewer", Source: "board"}); err == nil || !strings.Contains(err.Error(), "Routing") {
		t.Fatalf("no tiers: %v", err)
	}
	if board(t, dir) != before {
		t.Fatal("failed save changed board.yaml")
	}
}

func TestSaveRejectsUnknownTier(t *testing.T) {
	dir := setup(t)
	if err := Save(dir, "", Agent{Name: "reviewer", Tier: "nope", Source: "board"}); err == nil {
		t.Fatal("unknown tier saved")
	}
}

func TestSaveRejectsHarnessModelEffort(t *testing.T) {
	dir := setup(t)
	before := board(t, dir)
	for _, a := range []Agent{{Name: "reviewer", Harness: "claude"}, {Name: "reviewer", Model: "m"}, {Name: "reviewer", Effort: "high"}} {
		if err := Save(dir, "", a); err == nil || !strings.Contains(err.Error(), "tier") {
			t.Fatalf("%+v: %v", a, err)
		}
	}
	if board(t, dir) != before {
		t.Fatal("refused save changed board.yaml")
	}
}

// Old role values still read, flagged as deprecated; a tier role carries none.
func TestListDeprecatedRole(t *testing.T) {
	dir := setup(t)
	a := byName(List(dir, "", nil))["planner"]
	if a.Tier != "" || a.Harness != "pi" || a.Model != "openai-codex/gpt-6.1-sol" || a.Effort != "high" {
		t.Fatalf("legacy role still reads %+v", a)
	}
	if strings.Join(a.Deprecated, ",") != "harness,model,effort" {
		t.Fatalf("deprecated %v", a.Deprecated)
	}
	if err := Save(dir, "", Agent{Name: "planner", Tier: "fast", Source: "board"}); err != nil {
		t.Fatal(err)
	}
	if a := byName(List(dir, "", nil))["planner"]; len(a.Deprecated) != 0 || a.Harness != "" {
		t.Fatalf("tier role still deprecated %+v", a)
	}
}

// An unreadable routing.yaml fails the save with its cause and leaves board.yaml alone.
func TestSaveRoutingUnreadable(t *testing.T) {
	dir := setup(t)
	if err := os.WriteFile(routing.Path(), []byte("tiers: [\n"), 0644); err != nil {
		t.Fatal(err)
	}
	before := board(t, dir)
	if err := Save(dir, "", Agent{Name: "reviewer", Source: "board"}); err == nil {
		t.Fatal("save with unreadable routing succeeded")
	}
	if board(t, dir) != before {
		t.Fatal("failed save changed board.yaml")
	}
}

// A save writes the tier and drops the role's legacy agent, model and effort keys.
func TestSaveNeverWritesLegacyKeys(t *testing.T) {
	dir := setup(t)
	if err := Save(dir, "", Agent{Name: "planner", Tier: "fast", Source: "board"}); err != nil {
		t.Fatal(err)
	}
	b := board(t, dir)
	var line string
	for _, l := range strings.Split(b, "\n") {
		if strings.HasPrefix(strings.TrimSpace(l), "planner:") {
			line = l
		}
	}
	if line != "" && (strings.Contains(line, "agent") || strings.Contains(line, "model") || strings.Contains(line, "effort")) || !strings.Contains(line, "tier: fast") {
		t.Fatalf("planner role after a tier save: %q", line)
	}
}

// A role with a tier ignores stale agent, model and effort: the tier wins and one warning says so.
func TestTierWinsOverLegacy(t *testing.T) {
	dir := setup(t)
	writeFile(t, tasks.BoardConfigPath(dir), "roles:\n  planner: {tier: fast, agent: pi, model: m, effort: high}\n")
	cfg, err := tasks.LoadBoardConfig(dir)
	if err != nil {
		t.Fatal(err)
	}
	a := byName(List(dir, "", nil))["planner"]
	if a.Tier != "fast" || a.Harness != "" || a.Model != "" || a.Effort != "" || len(a.Deprecated) != 0 {
		t.Fatalf("tier role with stale legacy keys: %+v", a)
	}
	n := 0
	for _, w := range cfg.Warnings {
		if strings.Contains(w, "planner") {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("want one warning for planner, got %d: %v", n, cfg.Warnings)
	}
}

// A legacy role with skills keeps its harness and context on save (no tier, so the board still loads);
// a tier with context is refused before anything is written.
func TestSaveLegacyRoleKeepsContext(t *testing.T) {
	dir := setup(t)
	skills := []string{"qa"}
	if err := Save(dir, "", Agent{Name: "planner", Source: "board", ContextSet: true, RoleContext: tasks.RoleContext{Skills: &skills}}); err != nil {
		t.Fatal(err)
	}
	a := byName(List(dir, "", nil))["planner"]
	if a.Tier != "" || a.Harness != "pi" || a.Model != "openai-codex/gpt-6.1-sol" {
		t.Fatalf("legacy role with context lost its harness: %+v", a)
	}
	before := board(t, dir)
	if err := Save(dir, "", Agent{Name: "planner", Tier: "fast", Source: "board", ContextSet: true, RoleContext: tasks.RoleContext{Skills: &skills}}); err == nil {
		t.Fatal("tier with context saved")
	}
	if board(t, dir) != before {
		t.Fatal("refused save changed board.yaml")
	}
}

// The TUI's tier cycle sends no context keys; a legacy role that keeps context is refused cleanly, not with a board parse error.
func TestSaveTierWithoutContextKeysRefusesLegacyContext(t *testing.T) {
	dir := setup(t)
	mcp := []string{"tagent"}
	if err := Save(dir, "", Agent{Name: "reviewer", Source: "board", ContextSet: true, RoleContext: tasks.RoleContext{MCP: &mcp}}); err != nil {
		t.Fatal(err)
	}
	before := board(t, dir)
	err := Save(dir, "", Agent{Name: "reviewer", Tier: "fast", Source: "board"})
	if err == nil || !strings.Contains(err.Error(), "remove those from the role first") {
		t.Fatalf("want a clear refusal, got %v", err)
	}
	if board(t, dir) != before {
		t.Fatal("refused tier save changed board.yaml")
	}
}
