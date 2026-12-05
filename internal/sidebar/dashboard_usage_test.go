package sidebar

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"tagent/internal/harnessusage"
)

// The Usage card shows the configured harness usage rows under the provider
// quotas: one line each, a failure as "error".
func TestUsageCardHarnessRows(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir) // the built-in provider list
	old := usageRows
	used := 42.0
	usageRows = func() []harnessusage.Row {
		return []harnessusage.Row{
			{Harness: "pi-go", Label: "week", Used: &used},
			{Harness: "Claude API", Label: "month", Error: true},
		}
	}
	t.Cleanup(func() { usageRows = old })

	m := NewModel("%10")
	body := ansi.Strip(strings.Join(m.usageLines(40, 8), "\n"))
	if !strings.Contains(body, "pi-go week") || !strings.Contains(body, "42%") {
		t.Fatalf("usage row missing:\n%s", body)
	}
	if !strings.Contains(body, "Claude API month") || !strings.Contains(body, "error") {
		t.Fatalf("error row missing:\n%s", body)
	}
	if !strings.Contains(body, "Claude") || !strings.Contains(body, "Codex") {
		t.Fatalf("provider grid missing:\n%s", body)
	}

	// No codex entry: no Codex row.
	harnesses := filepath.Join(dir, "tagent", "harnesses.yml")
	if err := os.MkdirAll(filepath.Dir(harnesses), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(harnesses, []byte("harnesses:\n  - name: claude\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	body = ansi.Strip(strings.Join(m.usageLines(40, 8), "\n"))
	if strings.Contains(body, "Codex") || !strings.Contains(body, "Claude") {
		t.Fatalf("grid does not follow harnesses.yml:\n%s", body)
	}
}

// One provider still shows its grid when only header + that row fit: the quota
// outranks the configured harness rows.
func TestUsageCardSingleProviderGridFits(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	path := filepath.Join(dir, "tagent")
	if err := os.MkdirAll(path, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(path, "harnesses.yml"), []byte("harnesses:\n  - name: claude\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	old := usageRows
	used := 42.0
	usageRows = func() []harnessusage.Row { return []harnessusage.Row{{Harness: "pi-go", Label: "week", Used: &used}} }
	t.Cleanup(func() { usageRows = old })

	m := NewModel("%10")
	lines := m.usageLines(40, 4)
	body := ansi.Strip(strings.Join(lines, "\n"))
	if len(lines) != 4 || !strings.Contains(body, "Claude") || !strings.Contains(body, "5h") {
		t.Fatalf("claude grid missing from %d lines:\n%s", len(lines), body)
	}
	if strings.Contains(body, "Codex") || strings.Contains(body, "pi-go") {
		t.Fatalf("a 4-row card fits only the single-provider grid, tokens and sparkline:\n%s", body)
	}
}
