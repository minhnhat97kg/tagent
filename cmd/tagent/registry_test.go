package main

import (
	"slices"
	"testing"

	"tagent/internal/install"
	"tagent/internal/process"
	"tagent/internal/quota"
	"tagent/internal/roles"
	"tagent/internal/routing"
	"tagent/internal/scrape"
	"tagent/internal/sidebar"
	"tagent/internal/tmux"
)

// A harness registered once in roles is seen by every consumer that reads the
// registry: names, install, theme, tmux labels, screen scraper and routing.
func TestRegisteredHarnessSeenByAllConsumers(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	const name = "fake-all"
	undo := roles.Register(roles.HarnessSpec{
		Name:       name,
		Quota:      "fakeq",
		Color:      "agent_codex",
		EffortArgs: []string{"--effort", "{effort}"},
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
