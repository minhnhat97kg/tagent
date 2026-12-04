package main

import (
	"encoding/json"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"tagent/internal/spawn"
	"testing"
)

// exclusiveFixture sets HOME with claude user skills a, b, c and a project with a board role.
func exclusiveFixture(t *testing.T, skills string) (home, cwd string) {
	t.Helper()
	home = t.TempDir()
	t.Setenv("HOME", home)
	for _, name := range []string{"a", "b", "c"} {
		dir := filepath.Join(home, ".claude", "skills", name)
		os.MkdirAll(dir, 0700)
		os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte("---\nname: "+name+"\n---\nuser "+name+"\n"), 0600)
	}
	cwd = t.TempDir()
	os.MkdirAll(filepath.Join(cwd, ".tasks", "library", "skills", "a"), 0700)
	os.WriteFile(filepath.Join(cwd, ".tasks", "library", "skills", "a", "SKILL.md"), []byte("---\nname: a\n---\nlib a\n"), 0600)
	os.MkdirAll(filepath.Join(cwd, ".tasks"), 0700)
	os.WriteFile(filepath.Join(cwd, ".tasks", "board.yaml"), []byte("roles:\n  reviewer: {agent: claude, skills: "+skills+"}\n"), 0600)
	return home, cwd
}

// settingsArg returns the --settings path in args, or "" when absent.
func settingsArg(args []string) string {
	if i := slices.Index(args, "--settings"); i >= 0 && i+1 < len(args) {
		return args[i+1]
	}
	return ""
}

func readOverrides(t *testing.T, file string) map[string]string {
	t.Helper()
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]map[string]string
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc) != 1 {
		t.Fatalf("settings file has keys %v, want only skillOverrides", doc)
	}
	return doc["skillOverrides"]
}

func TestRoleArgsClaudeExclusiveSkills(t *testing.T) {
	_, cwd := exclusiveFixture(t, "[a]")
	args, err := spawn.RoleArgs(spawn.Opts{Agent: "claude", ConfigDir: cwd}, "reviewer")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(args, "--plugin-dir") {
		t.Fatalf("args %q lack --plugin-dir", args)
	}
	file := settingsArg(args)
	if file == "" {
		t.Fatalf("args %q lack --settings", args)
	}
	got := readOverrides(t, file)
	// a and b are user copies that must not load; the library copy of a loads as tlib:a.
	want := map[string]string{"a": "off", "b": "off", "c": "off"}
	if len(got) != len(want) {
		t.Fatalf("overrides %v, want %v", got, want)
	}
	for name, state := range want {
		if got[name] != state {
			t.Fatalf("overrides %v, want %v", got, want)
		}
	}
}

func TestRoleArgsClaudeSkillsUnsetNoSettings(t *testing.T) {
	_, cwd := exclusiveFixture(t, "[a]")
	os.WriteFile(filepath.Join(cwd, ".tasks", "board.yaml"), []byte("roles:\n  reviewer: {agent: claude, tools: [Read]}\n"), 0600)
	args, err := spawn.RoleArgs(spawn.Opts{Agent: "claude", ConfigDir: cwd}, "reviewer")
	if err != nil {
		t.Fatal(err)
	}
	if settingsArg(args) != "" || slices.Contains(args, "--plugin-dir") {
		t.Fatalf("unset skills changed args: %q", args)
	}
}

func TestRoleArgsClaudeSkillsEmpty(t *testing.T) {
	_, cwd := exclusiveFixture(t, "[]")
	args, err := spawn.RoleArgs(spawn.Opts{Agent: "claude", ConfigDir: cwd}, "reviewer")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(args, "--disable-slash-commands") || settingsArg(args) != "" {
		t.Fatalf("empty skills args %q, want --disable-slash-commands only", args)
	}
}

func TestRoleArgsClaudeExclusiveRepeat(t *testing.T) {
	_, cwd := exclusiveFixture(t, "[a]")
	first, err := spawn.RoleArgs(spawn.Opts{Agent: "claude", ConfigDir: cwd}, "reviewer")
	if err != nil {
		t.Fatal(err)
	}
	second, err := spawn.RoleArgs(spawn.Opts{Agent: "claude", ConfigDir: cwd}, "reviewer")
	if err != nil {
		t.Fatal(err)
	}
	if settingsArg(first) == settingsArg(second) {
		t.Fatal("two launches share one settings file")
	}
	if !maps.Equal(readOverrides(t, settingsArg(first)), readOverrides(t, settingsArg(second))) {
		t.Fatal("repeated launch changed the overrides")
	}
}

func TestExclusiveSettingsWriteFails(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root writes into a 0500 directory")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir := t.TempDir()
	os.Chmod(dir, 0500)
	t.Cleanup(func() { os.Chmod(dir, 0700) })
	if _, err := spawn.ExclusiveSkillSettings(dir, home, t.TempDir()); err == nil {
		t.Fatal("expected an error when the settings dir is read-only")
	}
}

func TestExclusiveNeverTouchesHome(t *testing.T) {
	home, cwd := exclusiveFixture(t, "[a]")
	snapshot := func() string {
		var sb strings.Builder
		filepath.WalkDir(home, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			info, _ := d.Info()
			sb.WriteString(p + " " + info.ModTime().String() + "\n")
			return nil
		})
		return sb.String()
	}
	before := snapshot()
	if _, err := spawn.RoleArgs(spawn.Opts{Agent: "claude", ConfigDir: cwd}, "reviewer"); err != nil {
		t.Fatal(err)
	}
	if after := snapshot(); after != before {
		t.Fatalf("HOME changed:\nbefore:\n%s\nafter:\n%s", before, after)
	}
}
