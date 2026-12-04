package main

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"testing"

	"tagent/internal/install"
	"tagent/internal/process"
	"tagent/internal/quota"
	"tagent/internal/roles"
	"tagent/internal/routing"
	"tagent/internal/scrape"
	"tagent/internal/sidebar"
	"tagent/internal/spawn"
	"tagent/internal/tmux"
)

// A harness registered once in roles is seen by every consumer that reads the
// registry: names, install, theme, tmux labels, screen scraper, routing and spawn.
// Compile-time Register, not yml: see .tasks/plans/178.md.
func TestRegisteredHarnessSeenByAllConsumers(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	const name = "fake-all"
	undo := roles.Register(roles.HarnessSpec{
		Name:       name,
		Quota:      "fakeq",
		Color:      "agent_codex",
		EffortArgs: []string{"--effort", "{effort}"},
		Spawn:      roles.SpawnSpec{SystemPrompt: "--fake-prompt"},
		Install: roles.InstallSpec{
			Detect: []string{".fake-all"},
			Instr:  ".fake-all/AGENTS.md",
		},
	})
	defer undo()

	if !slices.Contains(roles.HarnessNames(), name) || !roles.KnownHarness(name) {
		t.Errorf("roles: HarnessNames/KnownHarness do not see %s", name)
	}
	if got := roles.QuotaFor(name, ""); got != "fakeq" {
		t.Errorf("roles: QuotaFor = %q, want fakeq", got)
	}
	if got := roles.EffortFlags(name, "high"); !slices.Equal(got, []string{"--effort", "high"}) {
		t.Errorf("roles: EffortFlags = %v, want [--effort high]", got)
	}
	if !slices.Contains(install.Names(), name) {
		t.Errorf("install: Names = %v, missing %s", install.Names(), name)
	}
	if got := roles.SpawnFor(roles.Harness(name)).SystemPrompt; got != "--fake-prompt" {
		t.Errorf("spawn: SpawnFor(Harness(%s)).SystemPrompt = %q, want --fake-prompt", name, got)
	}

	th := sidebar.DefaultTheme()
	if got := th.AgentColor(tmux.AgentType(name)); got != th.AgentCodex {
		t.Errorf("sidebar: AgentColor = %v, want agent_codex %v", got, th.AgentCodex)
	}

	if got, ok := tmux.ParseAgentType(name); !ok || got != tmux.AgentType(name) {
		t.Errorf("tmux: ParseAgentType = (%q, %v)", got, ok)
	}

	snap := process.FromPSOutput(`
  100     1 zsh   -zsh
  200   100 ` + name + ` ` + name + ` --run
`)
	if got := scrape.DetectAgent(snap, 100); got != name {
		t.Errorf("scrape: DetectAgent = %q, want %s", got, name)
	}

	cfg := routing.Config{Tiers: map[string][]string{"fast": {name + ":m"}}}
	cands, err := cfg.Candidates("fast", quota.Snapshot{}, nil)
	if err != nil {
		t.Fatalf("routing: Candidates: %v", err)
	}
	if len(cands) != 1 || cands[0].Harness != name {
		t.Errorf("routing: Candidates = %+v, want one %s candidate", cands, name)
	}
}

// The launch command spawn.Agent builds per harness, pinned before the spawn
// switches move into the registry. Native: the role file sits in the harness's
// own agents directory. App-owned: instructions come from .tasks/agents.
// Codex has no native case: its agents directory is not read (not in
// roles.legacyHarnesses), and pi has no agents directory at all.
func TestSpawnArgvPerHarness(t *testing.T) {
	tmp := regexp.MustCompile(`(/tmp|/var/folders)/[^ '\n]*`)
	// A registered harness goes through the same spawn path as a built-in one.
	undo := roles.Register(roles.HarnessSpec{
		Name:  "fake-all",
		Spawn: roles.SpawnSpec{SystemPrompt: "--fake-prompt"},
	})
	defer undo()
	for _, tc := range []struct {
		harness string
		native  bool
		want    string
	}{
		{"claude", true, `claude --disable-slash-commands --agents '{"reviewer":{"description":"Reviewer","prompt":"Review carefully."}}' --agent reviewer`},
		{"claude", false, "claude --disable-slash-commands --append-system-prompt 'Your role is reviewer. Follow these instructions:\n\nReview carefully.'"},
		{"opencode", true, `env OPENCODE_CONFIG_CONTENT='{"agent":{"reviewer":{"description":"Reviewer","prompt":"Review carefully."}}}' opencode mini --agent reviewer`},
		{"opencode", false, "opencode"},
		{"codex", false, `env CODEX_HOME=<tmp> codex -c 'developer_instructions="Review carefully."'`},
		{"pi", false, "pi --no-skills --append-system-prompt 'Your role is reviewer. Follow these instructions:\n\nReview carefully.'"},
		{"fake-all", false, "fake-all --fake-prompt 'Your role is reviewer. Follow these instructions:\n\nReview carefully.'"},
	} {
		name := tc.harness + map[bool]string{true: "/native", false: "/app-owned"}[tc.native]
		t.Run(name, func(t *testing.T) {
			t.Setenv("XDG_CONFIG_HOME", t.TempDir())
			t.Setenv("HOME", t.TempDir())
			t.Setenv("TMUX_PANE", "%1")
			main, tree := t.TempDir(), t.TempDir()
			path := roles.LocalPath(main, "reviewer")
			if tc.native {
				path = filepath.Join(roles.DirFor(main, tc.harness), "reviewer.md")
			}
			if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte("---\ndescription: Reviewer\n---\nReview carefully."), 0600); err != nil {
				t.Fatal(err)
			}
			fake := tmux.NewFake()
			fake.Set("$1", "display-message", "-t", "%1", "-p", "#{session_id}")
			fakeProjectSession(fake, tree)
			restore := tmux.SetRunner(fake)
			_, _, _ = spawn.Agent(spawn.Opts{Agent: tc.harness, Role: "reviewer", ConfigDir: main, Cwd: tree})
			restore()
			var command string
			for _, call := range fake.Calls() {
				if len(call) > 0 && call[0] == "new-window" {
					command = call[len(call)-1]
				}
			}
			if command == "" {
				t.Fatal("harness launch not reached")
			}
			if got := tmp.ReplaceAllString(command, "<tmp>"); got != tc.want {
				t.Errorf("argv mismatch\n got: %s\nwant: %s", got, tc.want)
			}
		})
	}
}
