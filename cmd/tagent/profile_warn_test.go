package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"tagent/internal/roles"
	"tagent/internal/spawn"
)

// A profiles.toml harness is deprecated: roleHarness and spawn share one warning per process.
func TestProfileDeprecationWarnsOncePerProcess(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	os.MkdirAll(roles.GlobalDir(), 0700)
	os.WriteFile(filepath.Join(roles.GlobalDir(), "profiles.toml"), []byte("[planner]\nharness = 'pi'\n"), 0600)
	spawn.ProfileWarnOnce = sync.Once{}
	t.Cleanup(func() { spawn.ProfileWarnOnce = sync.Once{} })

	r, w, _ := os.Pipe()
	stderr := os.Stderr
	os.Stderr = w
	roleHarness(t.TempDir(), "planner")
	roleHarness(t.TempDir(), "planner")
	spawn.WarnProfileOnce("planner")
	os.Stderr = stderr
	w.Close()
	out, _ := io.ReadAll(r)
	if n := strings.Count(string(out), "profiles.toml planner"); n != 1 {
		t.Fatalf("want one warning per process, got %d:\n%s", n, out)
	}
}
