package agents

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"tagent/internal/roles"
	"tagent/internal/tasks"
)

const legacyBoard = `roles:
  planner: {agent: pi, model: openai-codex/gpt-6.1-sol, effort: high}
  reviewer: {agent: claude, model: opus}
  pm: {agent: claude, model: haiku}
  old: {agent: pi, model: nowhere/else}
  mcp-role: {agent: claude, model: sonnet, skills: []}
statuses:
  - {id: todo}
  - {id: done}
`

func setupLegacy(t *testing.T, profiles string) string {
	t.Helper()
	dir := setup(t)
	if err := os.WriteFile(filepath.Join(dir, ".tasks", "board.yaml"), []byte(legacyBoard), 0644); err != nil {
		t.Fatal(err)
	}
	if profiles != "" {
		writeFile(t, filepath.Join(roles.GlobalDir(), "profiles.toml"), profiles)
	}
	return dir
}

func changeFor(p Plan, role string) (Change, bool) {
	for _, c := range p.Changes {
		if c.Role == role {
			return c, true
		}
	}
	return Change{}, false
}

func TestMigrateMapping(t *testing.T) {
	dir := setupLegacy(t, "[implementer]\nharness = \"claude\"\nmodel = \"sonnet\"\n")
	p, err := PlanMigration(dir)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]struct {
		tier   string
		approx bool
	}{"reviewer": {"Smartest", false}, "pm": {"fast", false}, "old": {"fast", true}, "planner": {"fast", true}, "implementer": {"balance", false}}
	for role, w := range want {
		c, ok := changeFor(p, role)
		if !ok || c.Tier != w.tier || c.Approx != w.approx {
			t.Fatalf("%s: %+v (found %v)", role, c, ok)
		}
	}
	if c, _ := changeFor(p, "implementer"); !c.Created {
		t.Fatal("profile-only role not marked created")
	}
	if len(p.Skipped) != 1 || !strings.HasPrefix(p.Skipped[0], "mcp-role:") {
		t.Fatalf("skipped %v", p.Skipped)
	}
	if c, _ := changeFor(p, "planner"); c.Effort != "high" {
		t.Fatalf("dropped effort %q", c.Effort)
	}
}

func TestMigrateDryRunNoWrite(t *testing.T) {
	dir := setupLegacy(t, "")
	before := board(t, dir)
	if _, err := PlanMigration(dir); err != nil {
		t.Fatal(err)
	}
	if board(t, dir) != before {
		t.Fatal("planning changed board.yaml")
	}
}

func TestMigrateApplyAndIdempotent(t *testing.T) {
	profiles := "[reviewer]\nharness = \"claude\"\nmodel = \"opus\"\n"
	dir := setupLegacy(t, profiles)
	p, err := PlanMigration(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := ApplyMigration(dir, p); err != nil {
		t.Fatal(err)
	}
	b := board(t, dir)
	if strings.Contains(b, "planner: {agent") || strings.Contains(b, "reviewer: {agent") || !strings.Contains(b, "reviewer: {tier: Smartest}") {
		t.Fatalf("board after migrate:\n%s", b)
	}
	if !strings.Contains(b, "mcp-role: {agent: claude") {
		t.Fatal("skipped role changed")
	}
	again, err := PlanMigration(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(again.Changes) != 0 {
		t.Fatalf("second run changes %+v", again.Changes)
	}
	if got, _ := os.ReadFile(filepath.Join(roles.GlobalDir(), "profiles.toml")); string(got) != profiles {
		t.Fatal("profiles.toml rewritten")
	}
	if len(again.Unused) != 1 || again.Unused[0] != "reviewer" {
		t.Fatalf("unused %v", again.Unused)
	}
}

func TestMigrateNoProfiles(t *testing.T) {
	dir := setupLegacy(t, "")
	p, err := PlanMigration(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range p.Changes {
		if c.Created {
			t.Fatalf("created role without profiles: %+v", c)
		}
	}
}

// Apply writes only board.yaml: profiles.toml keeps its bytes and its file.
func TestMigrateKeepsProfiles(t *testing.T) {
	profiles := "[implementer]\nharness = \"claude\"\nmodel = \"sonnet\"\n"
	dir := setupLegacy(t, profiles)
	p, err := PlanMigration(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := ApplyMigration(dir, p); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(roles.GlobalDir(), "profiles.toml"))
	if err != nil || string(got) != profiles {
		t.Fatalf("profiles.toml changed: %q (%v)", got, err)
	}
}

// A write that cannot create its temp file fails with no partial board.yaml and no profile change.
func TestMigrateWriteFails(t *testing.T) {
	profiles := "[implementer]\nharness = \"claude\"\nmodel = \"sonnet\"\n"
	dir := setupLegacy(t, profiles)
	before := board(t, dir)
	p, err := PlanMigration(dir)
	if err != nil {
		t.Fatal(err)
	}
	tasksDir := filepath.Dir(tasks.BoardConfigPath(dir))
	if err := os.Chmod(tasksDir, 0555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(tasksDir, 0755) })
	if err := ApplyMigration(dir, p); err == nil {
		t.Fatal("migrate into a read-only directory succeeded")
	}
	if board(t, dir) != before {
		t.Fatal("failed migrate changed board.yaml")
	}
	if got, _ := os.ReadFile(filepath.Join(roles.GlobalDir(), "profiles.toml")); string(got) != profiles {
		t.Fatal("profiles.toml changed")
	}
}
