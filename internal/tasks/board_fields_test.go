package tasks

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 0 means no fire limit; a negative value is rejected on its line.
func TestParseMaxFiresZero(t *testing.T) {
	c, err := ParseBoardConfigFor("", []byte("max_fires_per_hour: 0\n"))
	if err != nil || c.MaxFiresPerHour != 0 {
		t.Fatalf("0 rejected or not kept: %d %v", c.MaxFiresPerHour, err)
	}
}

func TestParseMaxFiresNegative(t *testing.T) {
	_, err := ParseBoardConfigFor("", []byte("triggers: []\nmax_fires_per_hour: -1\n"))
	if err == nil || BoardConfigErrorLine(err) != 2 || !strings.Contains(err.Error(), "0 or more") {
		t.Fatalf("negative accepted or no line: %v", err)
	}
}

// Existing files without the new keys load to the same defaults as before.
func TestExistingConfigsUnchanged(t *testing.T) {
	c, err := ParseBoardConfigFor("", []byte(BoardExample))
	if err != nil {
		t.Fatal(err)
	}
	if c.MaxFiresPerHour != 20 || c.DefaultWorkflow != "feature" || c.Roles["planner"].Agent != "pi" {
		t.Fatalf("example changed: %+v", c)
	}
	c, err = ParseBoardConfigFor("", []byte("triggers: []\n"))
	if err != nil || c.MaxFiresPerHour != 20 {
		t.Fatalf("default fires = %d, %v", c.MaxFiresPerHour, err)
	}
}

// A saved value reads back the same, and comments and key order survive.
func TestSetBoardFieldRoundTrip(t *testing.T) {
	dir := t.TempDir()
	src := "# team board\nmax_fires_per_hour: 20 # per task\nroles:\n  planner:\n    agent: pi\n    model: m\n    # keep me\n  reviewer: {agent: claude}\n"
	if err := SaveBoardConfig(dir, []byte(src)); err != nil {
		t.Fatal(err)
	}
	if err := SetBoardField(dir, []string{"max_fires_per_hour"}, "0"); err != nil {
		t.Fatal(err)
	}
	if err := SetBoardField(dir, []string{"roles", "planner", "max_instances"}, "2"); err != nil {
		t.Fatal(err)
	}
	if err := SetBoardField(dir, []string{"roles", "reviewer", "tier"}, ""); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(BoardConfigPath(dir))
	got := string(b)
	for _, want := range []string{"# team board", "# per task", "# keep me", "max_fires_per_hour: 0"} {
		if !strings.Contains(got, want) {
			t.Fatalf("lost %q:\n%s", want, got)
		}
	}
	if strings.Index(got, "max_fires_per_hour") > strings.Index(got, "roles:") {
		t.Fatalf("key order changed:\n%s", got)
	}
	c, err := LoadBoardConfig(dir)
	if err != nil || c.MaxFiresPerHour != 0 || c.Roles["planner"].MaxInstances != 2 {
		t.Fatalf("reload: %+v %v", c, err)
	}
}

// An invalid value is refused and the file keeps its bytes.
func TestSetBoardFieldInvalidKeepsFile(t *testing.T) {
	dir := t.TempDir()
	src := "max_fires_per_hour: 5\nroles:\n  planner: {agent: pi, model: m}\n"
	if err := SaveBoardConfig(dir, []byte(src)); err != nil {
		t.Fatal(err)
	}
	for _, set := range [][]string{
		{"max_fires_per_hour"}, // "abc" below
		{"roles", "planner", "max_instances"},
	} {
		v := "-1"
		if set[0] == "max_fires_per_hour" {
			v = "abc"
		}
		err := SetBoardField(dir, set, v)
		if err == nil {
			t.Fatalf("%v=%s accepted", set, v)
		}
		if b, _ := os.ReadFile(BoardConfigPath(dir)); string(b) != src {
			t.Fatalf("file changed after rejected %v: %q", set, b)
		}
	}
	if err := SetBoardField(dir, []string{"roles", "ghost", "tier"}, "x"); err == nil {
		t.Fatal("unknown role accepted")
	}
}

// With no board.yaml, the first real change creates one from BoardExample, so
// roles and triggers are not lost and the file does not shadow the global one.
func TestSetBoardFieldCreatesFile(t *testing.T) {
	dir := t.TempDir()
	// BoardExample names the "feature" workflow, so the save validates against it.
	if err := os.MkdirAll(filepath.Join(dir, ".tasks", "workflows"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".tasks", "workflows", "feature.yml"), []byte("name: feature\njobs:\n  build: {agent: implementer}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := SetBoardField(dir, []string{"max_fires_per_hour"}, "7"); err != nil {
		t.Fatal(err)
	}
	c, err := LoadBoardConfig(dir)
	if err != nil || c.MaxFiresPerHour != 7 || len(c.Roles) == 0 || c.Roles["planner"].Agent != "pi" {
		t.Fatalf("created file: %+v %v", c, err)
	}
	if err := SetBoardField(t.TempDir(), []string{"default_workflow"}, ""); err != nil {
		t.Fatalf("clearing a missing file: %v", err)
	}
}

// Each change reads the file fresh, so edits made on disk are not lost.
func TestSetBoardFieldReadsFresh(t *testing.T) {
	dir := t.TempDir()
	if err := SaveBoardConfig(dir, []byte("max_fires_per_hour: 3\n")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(BoardConfigPath(dir), []byte("max_fires_per_hour: 3\nroles: {}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := SetBoardField(dir, []string{"max_fires_per_hour"}, "4"); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(BoardConfigPath(dir)); !strings.Contains(string(b), "roles: {}") {
		t.Fatalf("external edit lost:\n%s", b)
	}
}

// Strings that look like other types are quoted, so they reload as strings.
func TestSetBoardFieldQuotesNumericStrings(t *testing.T) {
	dir := t.TempDir()
	if err := SaveBoardConfig(dir, []byte("roles:\n  planner: {tier: fast}\n")); err != nil {
		t.Fatal(err)
	}
	if err := SetBoardField(dir, []string{"roles", "planner", "fresh_after"}, "3"); err != nil {
		t.Fatal(err)
	}
	c, err := LoadBoardConfig(dir)
	if err != nil || c.Roles["planner"].FreshAfter == nil || *c.Roles["planner"].FreshAfter != 3 || c.Roles["planner"].Tier != "fast" {
		t.Fatalf("reload: %+v %v", c.Roles["planner"], err)
	}
}
