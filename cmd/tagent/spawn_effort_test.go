package main

import (
	"os"
	"path/filepath"
	"strings"
	"tagent/internal/quota"
	"tagent/internal/routing"
	"tagent/internal/setup"
	"tagent/internal/spawn"
	"tagent/internal/tasks"
	"tagent/internal/tmux"
	"testing"
)

func TestEffortLaunch(t *testing.T) {
	for _, harness := range []string{"pi", "claude", "codex", "opencode", "unknown"} {
		for _, effort := range []string{"", "high", "bogus", "high; echo injected"} {
			t.Run(harness+"/"+effort, func(t *testing.T) {
				t.Setenv("TMUX_PANE", "%1")
				fake := tmux.NewFake()
				fake.Set("$1", "display-message", "-t", "%1", "-p", "#{session_id}")
				restore := tmux.SetRunner(fake)
				defer restore()
				cwd := t.TempDir()
				fakeProjectSession(fake, cwd)
				_, _, err := spawn.Agent(spawn.Opts{Agent: harness, Model: "model:high", Effort: effort, Cwd: cwd, Worktree: false})
				valid := effort == "" || (effort == "high" && harness != "opencode" && harness != "unknown")
				found := false
				for _, call := range fake.Calls() {
					if len(call) == 0 || call[0] != "new-window" {
						continue
					}
					found = true
					command := call[len(call)-1]
					want := setup.ShellQuote(harness) + " --model model:high"
					if effort != "" {
						switch harness {
						case "pi":
							want += " --thinking high"
						case "claude":
							want += " --effort high"
						case "codex":
							want += " -c " + setup.ShellQuote(`model_reasoning_effort="high"`)
						}
					}
					// Native skills are off by default; codex has its own CODEX_HOME, checked below.
					switch harness {
					case "claude":
						want += " --disallowedTools=Skill"
					case "pi":
						want += " --no-skills"
					}
					if strings.HasPrefix(command, "env CODEX_HOME=") {
						command = "codex " + command[strings.Index(command, " codex ")+len(" codex "):]
					}
					if command != want {
						t.Fatalf("command %q want %q", command, want)
					}
				}
				if found != valid {
					t.Fatalf("launch=%v valid=%v err=%v", found, valid, err)
				}
				if !valid && (err == nil || !strings.Contains(err.Error(), "effort")) {
					t.Fatal(err)
				}
				if !valid {
					for _, call := range fake.Calls() {
						if len(call) > 0 && (call[0] == "new-session" || call[0] == "new-window") {
							t.Fatal(call)
						}
					}
				}
			})
		}
	}
}

// fakeProjectSession declares the session creation spawn.Agent does for cwd.
func fakeProjectSession(f *tmux.Fake, cwd string) {
	f.Set("$1 @1", "new-session", "-d", "-s", tmux.SessionName(tasks.MainRoot(cwd)), "-c", tasks.MainRoot(cwd), "-P", "-F", "#{session_id} #{window_id}")
}

// A tier role's effort comes only from the candidate it starts on, never from the role's own effort.
func TestTierRoleEffortIsCandidateOnly(t *testing.T) {
	for _, tc := range []struct{ candidate, want string }{
		{"claude:haiku", ""},
		{"claude:haiku#low", "--effort low"},
	} {
		t.Run(tc.candidate, func(t *testing.T) {
			t.Setenv("TMUX_PANE", "%1")
			t.Setenv("XDG_CONFIG_HOME", t.TempDir())
			stubSpawnQuota(t, quota.Snapshot{})
			if err := os.MkdirAll(filepath.Dir(routing.Path()), 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(routing.Path(), []byte("tiers:\n  fast: [\""+tc.candidate+"\"]\n"), 0644); err != nil {
				t.Fatal(err)
			}
			cwd := t.TempDir()
			os.MkdirAll(filepath.Join(cwd, ".tasks"), 0755)
			os.WriteFile(filepath.Join(cwd, ".tasks", "board.yaml"), []byte("roles:\n  dev: {tier: fast, effort: medium}\n"), 0644)
			fake := tmux.NewFake()
			fake.Set("$1", "display-message", "-t", "%1", "-p", "#{session_id}")
			restore := tmux.SetRunner(fake)
			defer restore()
			fakeProjectSession(fake, cwd)
			// The fake records the new-window call and then reports it undeclared; only the command matters here.
			spawn.Agent(spawn.Opts{Role: "dev", Cwd: cwd})
			var command string
			for _, call := range fake.Calls() {
				if len(call) > 0 && call[0] == "new-window" {
					command = call[len(call)-1]
				}
			}
			if command == "" {
				t.Fatal("no pane launched")
			}
			if strings.Contains(command, "medium") || strings.Contains(command, "--effort") != (tc.want != "") || (tc.want != "" && !strings.Contains(command, tc.want)) {
				t.Fatalf("command %q; want effort from candidate only (%q)", command, tc.want)
			}
		})
	}
}
