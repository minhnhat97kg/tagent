package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"tagent/internal/harnessusage"
	"tagent/internal/metrics"
	"tagent/internal/quota"
	"tagent/internal/routing"
	"tagent/internal/spawn"
	"tagent/internal/tmux"
	"tagent/internal/usage"
)

type routedUsage struct{ snap quota.Snapshot }

func (routedUsage) Tokens(string) (usage.Tokens, bool)            { return usage.Tokens{}, false }
func (routedUsage) Context(string) (usage.Context, bool)          { return usage.Context{}, false }
func (routedUsage) Harness(string) ([]harnessusage.Reading, bool) { return nil, false }
func (routedUsage) Rows() []harnessusage.Row                      { return nil }
func (u routedUsage) Quota() quota.Snapshot                       { return u.snap }
func (routedUsage) State(string) metrics.State                    { return metrics.State{} }
func (routedUsage) Refresh(string, []tmux.SessionInfo) metrics.State {
	return metrics.State{}
}

// stubSpawnQuota makes routing see snap instead of the machine's accounts.
func stubSpawnQuota(t *testing.T, snap quota.Snapshot) {
	t.Helper()
	old := metrics.Usage
	metrics.Usage = routedUsage{snap: snap}
	t.Cleanup(func() { metrics.Usage = old })
}

// spawnRole writes a board and routing config, then returns the exact command
// spawn.Agent would run for o with Role set.
func spawnRole(t *testing.T, board, tiers string, snap quota.Snapshot, o spawn.Opts) (string, error) {
	t.Helper()
	t.Setenv("TMUX_PANE", "%1")
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if err := os.MkdirAll(filepath.Dir(routing.Path()), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(routing.Path(), []byte(tiers), 0600); err != nil {
		t.Fatal(err)
	}
	cwd := t.TempDir()
	if err := os.MkdirAll(filepath.Join(cwd, ".tasks"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cwd, ".tasks", "board.yaml"), []byte(board), 0600); err != nil {
		t.Fatal(err)
	}
	stubSpawnQuota(t, snap)
	fake := tmux.NewFake()
	fake.Set("$1", "display-message", "-t", "%1", "-p", "#{session_id}")
	restore := tmux.SetRunner(fake)
	defer restore()
	fakeProjectSession(fake, cwd)
	o.Cwd = cwd
	_, _, err := spawn.Agent(o)
	var command string
	for _, call := range fake.Calls() {
		if len(call) > 0 && call[0] == "new-window" {
			command = call[len(call)-1]
		}
	}
	return command, err
}

func exhaustedClaude() quota.Snapshot {
	used := 95.0
	return quota.Snapshot{Claude: quota.Provider{Five: quota.Window{Used: &used}}}
}

// A tier board role with no --agent follows the quota-aware board route, effort included.
func TestNewRoleFollowsRoutingQuota(t *testing.T) {
	const board = "roles:\n  dev: {tier: fast, effort: minimal}\n"
	const tiers = "tiers:\n  fast: [claude:haiku#high, pi:openai-codex/gpt-6-luna#low]\n"
	command, err := spawnRole(t, board, tiers, exhaustedClaude(), spawn.Opts{Role: "dev"})
	if command == "" {
		t.Fatal(err)
	}
	for _, want := range []string{"pi --model openai-codex/gpt-6-luna", "--thinking low"} {
		if !strings.Contains(command, want) {
			t.Fatalf("command %q lacks %q", command, want)
		}
	}
	if strings.Contains(command, "claude") {
		t.Fatalf("command %q ignored quota", command)
	}
}

// Explicit flags still choose the launch, even when the tier would spill.
func TestNewRoleExplicitAgentAndModelWin(t *testing.T) {
	const board = "roles:\n  dev: {tier: fast}\n"
	const tiers = "tiers:\n  fast: [claude:haiku#high, pi:openai-codex/gpt-6-luna]\n"
	for _, o := range []spawn.Opts{
		{Role: "dev", Agent: "claude", Model: "sonnet"},
		{Role: "dev", Model: "custom"},
	} {
		command, err := spawnRole(t, board, tiers, exhaustedClaude(), o)
		if command == "" {
			t.Fatal(err)
		}
		want := "claude --model " + o.Model
		if !strings.Contains(command, want) || strings.Contains(command, "pi ") {
			t.Fatalf("command %q lacks %q", command, want)
		}
	}
}

// A board role's instructions load as they do on a board dispatch, even though
// the role has no harness-native agent file.
func TestNewRoleGetsBoardRoleInstructions(t *testing.T) {
	const board = "roles:\n  dev: {tier: fast}\n"
	const tiers = "tiers:\n  fast: [claude:haiku, pi:openai-codex/gpt-6-luna]\n"
	t.Setenv("TMUX_PANE", "%1")
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	cwd := t.TempDir()
	if err := os.MkdirAll(filepath.Join(cwd, ".tasks", "agents"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cwd, ".tasks", "agents", "dev.md"), []byte("You are DEV.\n"), 0600); err != nil {
		t.Fatal(err)
	}
	stubSpawnQuota(t, exhaustedClaude())
	fake := tmux.NewFake()
	fake.Set("$1", "display-message", "-t", "%1", "-p", "#{session_id}")
	restore := tmux.SetRunner(fake)
	defer restore()
	fakeProjectSession(fake, cwd)
	// spawnRole writes its own board/routing in another cwd; write this one's too.
	if err := os.MkdirAll(filepath.Join(cwd, ".tasks"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cwd, ".tasks", "board.yaml"), []byte(board), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(routing.Path()), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(routing.Path(), []byte(tiers), 0600); err != nil {
		t.Fatal(err)
	}
	_, _, _ = spawn.Agent(spawn.Opts{Role: "dev", Cwd: cwd})
	var command string
	for _, call := range fake.Calls() {
		if len(call) > 0 && call[0] == "new-window" {
			command = call[len(call)-1]
		}
	}
	for _, want := range []string{"pi --model openai-codex/gpt-6-luna", "--append-system-prompt", "You are DEV."} {
		if !strings.Contains(command, want) {
			t.Fatalf("command %q lacks %q", command, want)
		}
	}
}

// An exhausted tier fails the launch with the routing reason instead of picking a candidate.
func TestNewRoleRoutingFailsWhenNoCandidate(t *testing.T) {
	command, err := spawnRole(t, "roles:\n  dev: {tier: fast}\n", "tiers:\n  fast: [claude:haiku]\n", exhaustedClaude(), spawn.Opts{Role: "dev"})
	if command != "" {
		t.Fatalf("started %q despite no candidate", command)
	}
	if err == nil || !strings.Contains(err.Error(), "tier fast exhausted") || !strings.Contains(err.Error(), "claude:haiku") {
		t.Fatalf("err=%v", err)
	}
}
