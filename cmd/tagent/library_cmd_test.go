package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"tagent/internal/exitcode"
	"testing"
)

func TestCLILibraryImport(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	skill := filepath.Join(home, ".claude", "skills", "demo")
	os.MkdirAll(skill, 0700)
	os.WriteFile(filepath.Join(skill, "SKILL.md"), []byte("---\nname: demo\n---\nDemo\n"), 0600)
	repo := t.TempDir()
	wd, _ := os.Getwd()
	os.Chdir(repo)
	t.Cleanup(func() { os.Chdir(wd) })

	run := func(args ...string) (int, string, string) {
		var out, errb bytes.Buffer
		code := cmdLibrary(args, &out, &errb)
		return code, out.String(), errb.String()
	}
	if code, out, _ := run("scan"); code != exitcode.OK || !strings.Contains(out, "demo") {
		t.Fatalf("scan: %d %q", code, out)
	}
	if code, out, _ := run("import", "skill:demo"); code != exitcode.OK || !strings.Contains(out, "imported skill:demo") {
		t.Fatalf("import: %d %q", code, out)
	}
	if _, err := os.Stat(filepath.Join(repo, ".tasks", "library", "skills", "demo", "SKILL.md")); err != nil {
		t.Fatalf("skill not copied: %v", err)
	}
	if code, out, _ := run("import", "skill:demo"); code != exitcode.OK || !strings.Contains(out, "exists skill:demo") {
		t.Fatalf("second import: %d %q", code, out)
	}
	if code, _, _ := run("import", "skill:nope"); code != exitcode.Failure {
		t.Fatalf("unknown name exit %d, want failure", code)
	}
	if code, _, _ := run("import"); code != exitcode.Usage {
		t.Fatalf("import without names exit %d, want usage", code)
	}
	if code, out, _ := run("init"); code != exitcode.OK || !strings.Contains(out, "playwright") {
		t.Fatalf("init: %d %q", code, out)
	}
	if code, _, _ := run(); code != exitcode.Usage {
		t.Fatalf("no args exit %d, want usage", code)
	}
}
