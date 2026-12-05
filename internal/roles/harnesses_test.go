package roles

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// builtinNames is the built-in list by name, in pick order.
func builtinNames() []string {
	var names []string
	for _, h := range registry {
		names = append(names, h.Name)
	}
	return names
}

func TestHarnessesFile(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	if !slices.Equal(HarnessNames(), builtinNames()) {
		t.Fatalf("no file: %v", HarnessNames())
	}
	path := filepath.Join(dir, "tagent", "harnesses.yml")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(s string) {
		if err := os.WriteFile(path, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("harnesses:\n  - name: pi\n  - name: aider\n    args: [--yes, 'a b']\n")
	if got := HarnessNames(); !slices.Equal(got, []string{"pi", "aider"}) {
		t.Fatalf("names: %v", got)
	}
	if h, err := ResolveHarness("/usr/bin/aider"); err != nil || h.Command != "/usr/bin/aider" || !slices.Equal(h.Args, []string{"--yes", "a b"}) {
		t.Fatalf("args: %v %v", h, err)
	}
	write("harnesses:\n  - name: pi\n  - name: aider\n  - name: Claude API\n    command: claude\n    env: {B: x y, A_DIR: ~/.claude-api}\n")
	t.Setenv("HOME", "/h")
	h, err := ResolveHarness("Claude API")
	if err != nil || h.Command != "claude" || Harness("Claude API") != "claude" ||
		!slices.Equal(h.EnvAssignments(), []string{"A_DIR=/h/.claude-api", "B=x y"}) {
		t.Fatalf("alias: %v %v", h, err)
	}
	// A configured list replaces the built-ins: claude is unknown unless the file names it.
	if !KnownHarness("aider") || KnownHarness("claude") || KnownHarness("dev") {
		t.Fatal("KnownHarness")
	}
	write("harnesses:\n  - name: pi\n    usage:\n      - {label: week, command: ./pct}\n      - command: other\n")
	if h, err := ResolveHarness("pi"); err != nil || !slices.Equal(h.Usage, []UsageSpec{{"week", "./pct"}, {"", "other"}}) {
		t.Fatalf("usage: %v %v", h, err)
	}
	write("harnesses:\n  - args: [x]\n")
	if _, err := ResolveHarness("claude"); err == nil {
		t.Fatal("want error for a nameless entry")
	}
	write("harnesses:\n  - name: pi\n    env: {'a b': x}\n")
	if _, err := ResolveHarness("pi"); err == nil {
		t.Fatal("want error for a bad env name")
	}
	if !slices.Equal(HarnessNames(), builtinNames()) {
		t.Fatalf("broken file: %v", HarnessNames())
	}
}

func TestRegisteredHarness(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	undo := Register(HarnessSpec{Name: "fake", Aliases: []string{"fake-2"}, Levels: []string{"fast", "deep"}, AgentDir: ".fake/agents", Color: "agent_pi"})
	if !KnownHarness("fake") || !slices.Contains(HarnessNames(), "fake") {
		t.Fatalf("names: %v", HarnessNames())
	}
	if h, ok := Agent("fake"); !ok || h.Color != "agent_pi" {
		t.Fatalf("agent: %v %v", h, ok)
	}
	if label, ok := ScrapeLabel("fake"); !ok || label != "fake" {
		t.Fatalf("scrape: %q %v", label, ok)
	}
	if got := Efforts("fake"); !slices.Equal(got, []string{"fast", "deep"}) {
		t.Fatalf("efforts: %v", got)
	}
	if Harness("fake-2") != "fake" {
		t.Fatalf("alias: %q", Harness("fake-2"))
	}
	dir := t.TempDir()
	if got, want := DirFor(dir, "fake"), filepath.Join(dir, ".fake", "agents"); got != want {
		t.Fatalf("dir: %q want %q", got, want)
	}
	undo()
	if KnownHarness("fake") || slices.Contains(HarnessNames(), "fake") {
		t.Fatalf("after undo: %v", HarnessNames())
	}
	if !slices.Equal(HarnessNames(), builtinNames()) {
		t.Fatalf("builtins changed: %v", HarnessNames())
	}
}

// The detected-only labels keep their old reach: recognised in panes, scraped
// only where they were before. Antigravity was never scraped.
func TestDetectedOnlyLabels(t *testing.T) {
	for _, name := range []string{"antigravity", "cursor-agent", "aider"} {
		if _, ok := Agent(name); !ok {
			t.Errorf("Agent(%q) missing", name)
		}
		if KnownHarness(name) {
			t.Errorf("%q must not be pickable", name)
		}
	}
	if _, ok := ScrapeLabel("antigravity"); ok {
		t.Error("antigravity must not be scraped")
	}
	for _, name := range []string{"aider", "cursor-agent", "claude", "amp"} {
		if _, ok := ScrapeLabel(name); !ok {
			t.Errorf("ScrapeLabel(%q) missing", name)
		}
	}
}

func TestRegisteredHarnessQuotaAndEffort(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	undo := Register(HarnessSpec{Name: "fake-q", Levels: []string{"fast", "deep"}, Quota: "codex", EffortArgs: []string{"--speed", "{effort}"}})
	defer undo()
	if got := QuotaFor("fake-q", ""); got != "codex" {
		t.Fatalf("QuotaFor = %q, want codex", got)
	}
	if !IsQuota("codex") || IsQuota("fake-q") {
		t.Fatal("IsQuota: codex is a quota, the harness name is not")
	}
	if got := EffortFlags("fake-q", "deep"); !slices.Equal(got, []string{"--speed", "deep"}) {
		t.Fatalf("EffortFlags = %v", got)
	}
	if got := EffortFlags("amp", "deep"); got != nil {
		t.Fatalf("amp takes no effort, got %v", got)
	}
	if got := QuotaFor("pi", "openai-codex/gpt-5"); got != "codex" {
		t.Fatalf("pi on openai-codex QuotaFor = %q, want codex", got)
	}
	if got := QuotaFor("pi", "anthropic/x"); got != "" {
		t.Fatalf("pi on another provider QuotaFor = %q, want none", got)
	}
}

// The usage display follows harnesses.yml: a built-in quota is configured by an
// entry of its kind without env, and shown unless every such entry hides it.
func TestQuotaRowsFollowConfig(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	path := filepath.Join(dir, "tagent", "harnesses.yml")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	check := func(wantConfigured, wantShown []string) {
		t.Helper()
		configured, shown := QuotaRows()
		for _, name := range []string{"claude", "codex"} {
			if configured[name] != slices.Contains(wantConfigured, name) || shown[name] != slices.Contains(wantShown, name) {
				t.Fatalf("configured=%v shown=%v, want %v %v", configured, shown, wantConfigured, wantShown)
			}
		}
	}
	check([]string{"claude", "codex"}, []string{"claude", "codex"}) // no file: the built-ins
	if err := os.WriteFile(path, []byte("harnesses: []\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	check([]string{"claude", "codex"}, []string{"claude", "codex"}) // an empty file too
	write := func(s string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("harnesses:\n  - name: claude\n  - name: pi\n")
	check([]string{"claude"}, []string{"claude"}) // no codex entry, no codex row
	write("harnesses:\n  - name: Claude API\n    command: claude\n    env: {CLAUDE_CONFIG_DIR: ~/.claude-api}\n")
	check(nil, nil) // another account: not the subscription quota
	write("harnesses:\n  - name: claude\n    hide_quota: true\n")
	check([]string{"claude"}, nil) // still read for routing, not shown
}
