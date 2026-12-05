package agents

import (
	"os"
	"path/filepath"
	"testing"
)

// A test binary never execs a harness CLI: `opencode models` starts a server
// that outlives the test.
func TestModelsNeverExecInTests(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	bin, marker := t.TempDir(), filepath.Join(t.TempDir(), "ran")
	for _, name := range []string{"opencode", "pi", "codex"} {
		script := "#!/bin/sh\necho " + name + " >> " + marker + "\n"
		if err := os.WriteFile(filepath.Join(bin, name), []byte(script), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin)
	refreshModels()
	if b, err := os.ReadFile(marker); err == nil {
		t.Fatalf("a test ran a harness CLI: %s", b)
	}
}
