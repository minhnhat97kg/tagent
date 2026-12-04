package spawn

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"gopkg.in/yaml.v3"

	"tagent/internal/roles"
	"tagent/internal/routing"
	"tagent/internal/setup"
	"tagent/internal/tasks"
	"tagent/internal/tmux"
	"tagent/internal/workplace"
)

// Opts is everything `new` (and fanout/plan/restore, which build on
// it) can ask for.
type Opts struct {
	Name, Agent, Model, Effort, Cwd, Role string
	Ticket                                string // bind the pane to this ticket (per-ticket chat)
	ConfigDir                             string
	Worktree                              bool
	Args                                  []string         // extra agent arguments
	Wait                                  bool             // wait until the agent reports a status
	Terminal                              bool             // a plain login shell, no harness; kept from the idle sweep
	Window                                string           // tmux window name (default: Name)
	PromptHasRole                         bool             // the caller puts the role's instructions in its prompt (dispatch)
	BoardRole, Preset                     string           // board.yaml role whose context applies; preset "scout" overrides it
	BrowserProfile                        string           // a browser ticket's Chrome profile dir; set on the browser MCP server's args
	Remote                                workplace.Remote // a remote ticket's host and dir: the harness runs over ssh there (empty = local)
	Container                             string           // a docker ticket's container: the harness runs in it via docker exec (empty = not docker)
}

// Pane options recording how an agent was started (restore, merge).
const (
	RoleOption   = "@agent_role"
	WtRepoOption = "@agent_wt_repo"
)

// ProfileWarnOnce gates the profiles.toml deprecation line to one per process.
var ProfileWarnOnce sync.Once

// WarnProfileOnce tells the user, once per process, that a role still takes harness or
// model from profiles.toml. Whichever read comes first prints it.
func WarnProfileOnce(role string) {
	ProfileWarnOnce.Do(func() {
		fmt.Fprintf(os.Stderr, "tagent: profiles.toml %s: harness and model are deprecated; run tagent agents migrate\n", role)
	})
}

// Agent starts an agent in a new window of its project session and
// returns its pane id, plus a warning worth showing (no status yet).
func Agent(o Opts) (pane, warn string, err error) {
	if o.Cwd == "" {
		o.Cwd, _ = os.Getwd()
	}
	if o.Terminal {
		// A terminal has no harness, role or model, and never reports a status.
		o.Agent, o.Model, o.Effort, o.Role, o.Args, o.Wait = "", "", "", "", nil, false
		o.BoardRole, o.Preset = "", ""
	}
	contextRole := cmp.Or(o.BoardRole, o.Role) // before a board-only role clears o.Role

	if o.ConfigDir == "" {
		o.ConfigDir = o.Cwd
	}
	if o.Ticket != "" {
		if _, err := tasks.Get(tasks.Scope(o.ConfigDir), o.Ticket); err != nil {
			return "", "", fmt.Errorf("ticket %q: %w", o.Ticket, err)
		}
	}
	// A role declared only in .tasks/board.yaml (e.g. pi roles) has no definition
	// file: start its harness/model directly, named after the role.
	if o.Role != "" {
		if cfg, err := tasks.LoadBoardConfig(o.ConfigDir); err == nil {
			if br, ok := cfg.Roles[o.Role]; ok {
				if _, def := roles.GetIn(o.ConfigDir, o.Role); !def {
					if br.Tier != "" && o.Agent == "" {
						// A one-shot CLI has no quota reading yet, so a tier role starts on its first candidate;
						// an explicit --model keeps its model.
						rc, err := routing.Load()
						if err != nil {
							return "", "", err
						}
						c, err := rc.First(br.Tier)
						if err != nil {
							return "", "", err
						}
						// The effort is the candidate's only, as in board dispatch; the role's own effort is ignored.
						o.Agent, o.Model, o.Effort = c.Harness, cmp.Or(o.Model, c.Model), c.Effort
						if tasks.ValidateEffort(o.Agent, o.Effort) != nil {
							o.Effort = ""
						}
					} else {
						o.Agent, o.Model = cmp.Or(o.Agent, br.Agent), cmp.Or(o.Model, br.Model)
						if br.Tier == "" {
							o.Effort = cmp.Or(o.Effort, br.Effort)
						}
					}
					if o.Name == "" {
						o.Name = FreeName(o.Role)
					}
					o.Role = ""
				}
			}
		}
	}
	if o.Role != "" {
		profile := roles.ProfileFor(o.Role)
		if profile.Harness != "" || profile.Model != "" {
			WarnProfileOnce(o.Role)
		}
		if o.Agent == "" {
			o.Agent = profile.Harness
		}
		if o.Model == "" {
			o.Model = profile.Model
		}
	}
	if o.Agent == "" {
		o.Agent, _ = tmux.GetOption(tmux.AgentOption)
		if o.Agent == "" {
			o.Agent = "claude"
		}
	}
	spec, err := roles.ResolveHarness(o.Agent)
	if err != nil {
		return "", "", err
	}
	effortArgs, err := nativeEffortArgs(o.Agent, o.Effort)
	if err != nil {
		return "", "", err
	}
	o.Agent = spec.Command
	var role roles.Definition
	if o.Role != "" {
		var ok bool
		if role, ok = roles.GetIn(o.ConfigDir, o.Role); !ok {
			return "", "", fmt.Errorf("unknown repo agent %q (have: %s)", o.Role, strings.Join(roles.NamesIn(o.ConfigDir), ", "))
		}
		if o.Name == "" {
			o.Name = FreeName(strings.ReplaceAll(o.Role, "/", "-"))
		}
	}
	if o.Name != "" && (strings.ContainsAny(o.Name, " \t|/") || tmux.ResolvePane(o.Name) != o.Name) {
		return "", "", fmt.Errorf("name %q is invalid or already used", o.Name)
	}
	if o.Model == "" {
		o.Model, _ = tmux.GetOption("@agent_model")
	}
	// One session per project, chosen from the cwd before any worktree switch.
	session, spare, err := tmux.ProjectSession(tasks.MainRoot(o.Cwd))
	if err != nil {
		return "", "", err
	}
	var repo, branch string
	if o.Worktree {
		if o.Name == "" {
			return "", "", errors.New("--worktree needs --name (it names the branch)")
		}
		if repo, branch, o.Cwd, err = workplace.Add(o.Cwd, o.Name); err != nil {
			return "", "", err
		}
	}

	contextArgs, err := RoleArgs(o, contextRole)
	if err != nil {
		return "", "", err
	}
	if err := NoteUnappliedLibrary(o, contextRole); err != nil {
		return "", "", err
	}
	args := append(append(append(append([]string(nil), spec.Args...), o.Args...), effortArgs...), contextArgs...)
	if isClaude(o.Agent) {
		flags, _ := tmux.GetOption("@agent_claude_flags")
		args = append(args, strings.Fields(flags)...)
	}
	// Only a legacy file in the running harness's own agents directory is loaded by
	// that harness natively. App-owned instructions arrive in the dispatch prompt.
	native := o.Remote.Host == "" && o.Container == "" && o.Role != "" && role.Native && role.Harness == roles.Harness(o.Agent) // the host has no local role file
	roleEnv := ""
	hs := roles.SpawnFor(roles.Harness(o.Agent))
	if hs.RoleHome && o.Remote.Host == "" && o.Container == "" {
		home, err := CodexRoleHome(o, contextRole, codexBase(spec.EnvAssignments()))
		if err != nil {
			return "", "", err
		}
		if home != "" {
			roleEnv = "env CODEX_HOME=" + setup.ShellQuote(home) + " "
		}
	}
	if native && o.ConfigDir != o.Cwd && (hs.InlineFlag != "" || hs.InlineEnv != "") {
		config, e := NativeRoleConfig(role)
		if e != nil {
			return "", "", e
		}
		if hs.InlineFlag != "" {
			args = append(args, hs.InlineFlag, config)
		} else {
			roleEnv = "env " + hs.InlineEnv + "=" + setup.ShellQuote(config) + " "
		}
	}
	if o.Model != "" {
		args = append([]string{"--model", o.Model}, args...)
	}
	if native {
		if hs.DeveloperInstr {
			// Codex has no standalone --agent flag; pass the repo agent's developer instructions.
			args = append(args, "-c", "developer_instructions="+strconv.Quote(role.Instructions))
		} else if hs.NativeFirst {
			args = append(append(append([]string(nil), hs.NativeRole...), o.Role), args...)
		} else if len(hs.NativeRole) > 0 {
			args = append(append(args, hs.NativeRole...), o.Role)
		}
	} else if text := strings.TrimSpace(role.Instructions); o.Role != "" && text != "" && !o.PromptHasRole {
		// App-owned instructions (.tasks/agents/<role>.md): no dispatch prompt
		// carries them here (`new`, ask, fanout, chat), so hand them to the harness.
		// ponytail: opencode/gemini/copilot/amp have no such flag; they still get them only via dispatch.
		if hs.SystemPrompt != "" {
			args = append(args, hs.SystemPrompt, "Your role is "+o.Role+". Follow these instructions:\n\n"+text)
		} else if hs.DeveloperInstr {
			args = append(args, "-c", "developer_instructions="+strconv.Quote(text))
		}
	}
	command := envPrefix(spec) + roleEnv + setup.ShellQuote(o.Agent)
	for _, a := range args {
		command += " " + setup.ShellQuote(a)
	}
	if o.Terminal {
		command = setup.ShellQuote(cmp.Or(os.Getenv("SHELL"), "/bin/sh")) + " -l"
	}
	if o.Remote.Host != "" {
		// Keepalives: a silent network drop ends ssh (and so the pane) after ~45 s.
		command = "exec ssh -t -o BatchMode=yes -o ServerAliveInterval=15 -o ServerAliveCountMax=3 " + setup.ShellQuote(o.Remote.Host) + " " + setup.ShellQuote("cd "+setup.ShellQuote(o.Remote.Dir)+" && exec "+command)
	}
	if o.Container != "" {
		command = "exec docker exec -it -w /work " + setup.ShellQuote(o.Container) + " sh -c " + setup.ShellQuote(command)
	}
	win := o.Window
	if win == "" {
		win = o.Name
	}
	if win == "" && o.Terminal {
		win = "terminal"
	}
	if win == "" {
		win = filepath.Base(o.Agent)
	}
	if pane, err = tmux.RunTmuxCapture("new-window", "-d", "-t", session+":", "-n", win, "-c", o.Cwd, "-P", "-F", "#{pane_id}", command); err != nil {
		return "", "", err
	}
	if spare != "" { // the new background session's empty first window
		tmux.RunTmux("kill-window", "-t", spare)
	}
	if o.Terminal {
		tmux.SetPaneOption(pane, tmux.PaneKeep, "1")
	}
	if o.Remote.Host != "" || o.Container != "" {
		// Src first: a scrape tick between the two writes must not see a hooked pane.
		tmux.SetPaneOption(pane, tmux.PaneAgentSrc, tmux.AgentSrcRemote)
		tmux.SetPaneOption(pane, tmux.PaneAgent, roles.Harness(o.Agent))
	}
	tagSession(pane, tasks.MainRoot(o.ConfigDir))
	if o.Name != "" {
		tmux.SetPaneOption(pane, tmux.PaneName, o.Name)
	}
	if o.Ticket != "" {
		// The project scope, not just the id: a tool call can come from a worktree
		// and must still resolve to the same board.
		tmux.SetPaneOption(pane, tmux.PaneTicket, tasks.TicketScope(o.ConfigDir, o.Ticket))
	}
	if o.Role != "" {
		tmux.SetPaneOption(pane, RoleOption, o.Role)
	}
	if o.Worktree {
		tmux.SetPaneOption(pane, WtRepoOption, repo)
		tmux.SetPaneOption(pane, tmux.PaneWorktreeName, o.Name)
		tmux.SetPaneOption(pane, tmux.PaneWorktreeBranch, branch)
	}
	if !o.Wait {
		return pane, "", nil
	}
	if warn = WaitReady(pane); warn != "" && strings.Contains(warn, "exited") {
		return "", "", errors.New(warn)
	}
	return pane, warn, nil
}

// envPrefix sets the harness's configured environment on its command line.
func envPrefix(spec roles.HarnessSpec) string {
	words := spec.EnvAssignments()
	if len(words) == 0 {
		return ""
	}
	prefix := "env "
	for _, w := range words {
		prefix += setup.ShellQuote(w) + " "
	}
	return prefix
}

// nativeEffortArgs preserves the requested level; model support is checked by the harness.
// name is the harness as picked, so its harnesses.yml efforts apply.
func nativeEffortArgs(name, effort string) ([]string, error) {
	if effort == "" {
		return nil, nil
	}
	if err := tasks.ValidateEffort(name, effort); err != nil {
		return nil, err
	}
	args := roles.EffortFlags(name, effort)
	if args == nil {
		return nil, fmt.Errorf("effort is unsupported for %s", name)
	}
	return args, nil
}

// NativeRoleConfig supplies the live main-checkout definition without copying
// configuration into the execution tree or changing the harness's working directory.
func NativeRoleConfig(role roles.Definition) (string, error) {
	definition := map[string]any{}
	prompt := role.Instructions
	if strings.HasPrefix(prompt, "---\n") {
		front, body, ok := strings.Cut(prompt[4:], "\n---")
		if !ok {
			return "", fmt.Errorf("invalid agent frontmatter: %s", role.Path)
		}
		if err := yaml.Unmarshal([]byte(front), &definition); err != nil {
			return "", err
		}
		prompt = strings.TrimSpace(body)
	}
	delete(definition, "name")
	definition["prompt"] = prompt
	if role.Harness == "claude" {
		// Claude's markdown tools list is comma-separated; --agents expects an array.
		for _, key := range []string{"tools", "disallowedTools"} {
			if value, ok := definition[key].(string); ok {
				var tools []string
				for _, tool := range strings.Split(value, ",") {
					if tool = strings.TrimSpace(tool); tool != "" {
						tools = append(tools, tool)
					}
				}
				definition[key] = tools
			}
		}
		if _, ok := definition["description"]; !ok {
			definition["description"] = role.Name
		}
	}
	agents := map[string]any{role.Name: definition}
	var config any = agents
	if role.Harness == "opencode" {
		// Preserve explicitly supplied inline settings, overriding only this role.
		existing := map[string]any{}
		if content := os.Getenv("OPENCODE_CONFIG_CONTENT"); content != "" {
			if err := json.Unmarshal([]byte(content), &existing); err != nil {
				return "", err
			}
		}
		if prior, ok := existing["agent"].(map[string]any); ok {
			for name, value := range prior {
				if name != role.Name {
					agents[name] = value
				}
			}
		}
		existing["agent"] = agents
		config = existing
	}
	data, err := json.Marshal(config)
	return string(data), err
}

func isClaude(agent string) bool { return filepath.Base(strings.Fields(agent + " x")[0]) == "claude" }

// FreeName returns base, or base-2, base-3… if taken.
func FreeName(base string) string {
	name := base
	for i := 2; tmux.ResolvePane(name) != name; i++ {
		name = base + "-" + strconv.Itoa(i)
	}
	return name
}

// WaitReady waits until a hook or the scraper reports a status; returns a
// warning ("" = ready).
func WaitReady(pane string) string {
	deadline := time.Now().Add(newReadyTimeout)
	for time.Now().Before(deadline) {
		if _, alive := tmux.PaneSessionName(pane); !alive {
			return pane + " exited during startup"
		}
		switch tmux.GetPaneOptionValue(pane, tmux.PaneStatusOpt) {
		case "":
		case string(tmux.StatusWaiting):
			return pane + " is waiting on a startup prompt (e.g. folder trust) — answer it in the pane"
		default:
			return ""
		}
		time.Sleep(WaitPoll)
	}
	return fmt.Sprintf("%s started but reported no status within %s", pane, newReadyTimeout)
}

// SendText types text into pane and presses Enter.
func SendText(pane, text string) { tmux.TypeLine(pane, text) }

// ─── worktrees ───────────────────────────────────────────────────────────

// Git runs git in dir and returns its output.
func Git(dir string, args ...string) (string, error) { return workplace.Run(dir, args...) }

// agentWorktree finds an agent's worktree from the current repo.

// WaitPoll is how often the startup wait and the pane waits check a status.
const WaitPoll = 500 * time.Millisecond

// newReadyTimeout bounds the wait for an agent to report its first status.
var newReadyTimeout = 30 * time.Second

// tagSession marks the session and pane as owned by a repo, so `sessions gc`
// knows which sessions tagent made.
func tagSession(pane, owner string) {
	if owner == "" {
		return
	}
	tmux.SetPaneOption(pane, tmux.OwnerOpt, owner)
	if s, ok := tmux.PaneSessionName(pane); ok {
		tmux.RunTmux("set", "-t", s, tmux.OwnerOpt, owner)
	}
}
