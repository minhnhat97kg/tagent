package roles

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"tagent/internal/apppath"
)

// HarnessSpec is one entry of harnesses.yml: the listed name, the binary it
// runs (the name when empty), and the arguments and environment every launch of
// it gets. A leading ~/ in an env value is the home directory. Usage commands
// feed the web Usage panel. Efforts are the levels it accepts: nil keeps the
// built-in levels of its kind, empty means it takes no effort. HideQuota hides
// the built-in quota row of a shared account (see QuotaRows); it does not stop
// routing from reading the quota.
type HarnessSpec struct {
	Name      string            `yaml:"name"`
	Command   string            `yaml:"command"`
	Args      []string          `yaml:"args"`
	Env       map[string]string `yaml:"env"`
	Usage     []UsageSpec       `yaml:"usage"`
	Efforts   []string          `yaml:"efforts"`
	HideQuota bool              `yaml:"hide_quota"`

	// Facts set in code and never read from yml. Aliases are command base names
	// that count as this harness. Levels are the effort levels a command of this
	// kind accepts (nil: none). AgentDir is its own agents directory under the
	// repo ("" none). Color is the theme token of its agent color ("" none).
	// Scraped: the screen scraper detects it by process name (the name itself for
	// a registered harness; set explicitly for detected-only agents).
	Aliases  []string `yaml:"-"`
	Levels   []string `yaml:"-"`
	AgentDir string   `yaml:"-"`
	Color    string   `yaml:"-"`
	Scraped  bool     `yaml:"-"`
	// Quota is the usage quota a command of this kind draws on: "claude", "codex"
	// ("" none). EffortArgs is the argv that passes a level, "{effort}" for the
	// level itself (nil: no effort flag). Install is how `tagent install` wires it.
	Quota      string      `yaml:"-"`
	EffortArgs []string    `yaml:"-"`
	Spawn      SpawnSpec   `yaml:"-"`
	Install    InstallSpec `yaml:"-"`
}

// SpawnSpec is how spawnAgent launches a harness with a role. A zero field means
// the harness has no such flag. Only code sets it.
type SpawnSpec struct {
	NativeRole     []string // argv that loads a native role; the role name follows it
	NativeFirst    bool     // NativeRole goes before the other args (opencode), else after them (claude)
	InlineFlag     string   // flag that passes every role definition inline ("--agents")
	InlineEnv      string   // env var that does the same instead (opencode)
	SystemPrompt   string   // flag that passes app-owned instructions ("--append-system-prompt")
	DeveloperInstr bool     // instructions go as codex developer_instructions (-c)
	RoleHome       bool     // the role's CODEX_HOME applies, and the harness takes no flags (codex)
	SkillFlag      string   // flag per library skill ("--skill")
	NoSkills       string   // flag that turns the harness's own skills off, first ("--no-skills")
	SkillPlugin    bool     // library skills go in a plugin dir (claude)
	Chat           bool     // chat can type context into this harness
}

// InstallSpec is how `tagent install` wires a harness into its config. Paths are
// relative to $HOME. Only code sets it; a harnesses.yml entry has none.
type InstallSpec struct {
	Detect  []string // a path (contains "/" or starts with ".") or a binary on PATH shows the harness is present
	Hooks   string   // JSON hooks file
	Skills  string   // skills root (<root>/tagent/SKILL.md)
	File    string   // extension/plugin file to write ("" none)
	Plugin  string   // what File holds: "opencode" or "pi" (install builds it; "" none)
	Legacy  []string // files older installs wrote; removed on install and uninstall
	Instr   string   // global instructions file for a marked block
	Note    string   // shown after install
	MCP     MCPReg   // how to register the `tagent mcp` server
	Rtk     RtkWiring
	RtkSkip string // why rtk does not wire this harness ("" when it does)
	// CodeMode is set for a harness whose global settings carry the Code Mode
	// toggle that install turns on and uninstall turns off.
	CodeMode bool
}

// MCPReg registers `tagent mcp` with a harness: through its own CLI (CLI != "")
// or by merging one entry into a JSON config.
type MCPReg struct {
	CLI   string   // binary with `mcp add|remove` subcommands
	Add   []string // extra args before the server name
	File  string   // JSON config (relative to $HOME)
	Key   string   // map of servers in that file
	Shape string   // entry shape: "" = {command,args}, "command-array" (command is a list), "copilot"
}

// RtkWiring is the `rtk init` flags for a harness. Check is a file (relative to
// $HOME) that shows the harness is already wired when it contains Needle. Zero
// Args means rtk does not wire the harness. Plugin is a file rtk writes for this
// harness alone: unwiring removes it, because `rtk init --uninstall` would also
// strip the other harnesses' wiring.
type RtkWiring struct {
	Args   []string
	Check  string
	Needle string
	Plugin string
}

// RtkOpenCodePlugin is written by `rtk init --opencode`; `rtk init --uninstall`
// for any other harness also deletes it.
const RtkOpenCodePlugin = ".config/opencode/plugins/rtk.ts"

// UsageSpec is one usage row of a harness: a shell command that prints the
// percentage used.
type UsageSpec struct {
	Label   string `yaml:"label"`
	Command string `yaml:"command"`
}

var envName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

var effortName = regexp.MustCompile(`^[a-z0-9]+$`)

// kindEfforts are the levels a kind's command can pass on (see nativeEffortArgs); nil when it takes none.
func kindEfforts(kind string) []string {
	h, _ := kindSpec(kind)
	return h.Levels
}

// kindSpec is the built-in entry of a kind, by name or alias; false when there is none.
func kindSpec(kind string) (HarnessSpec, bool) {
	for _, h := range registry {
		if h.Name == kind || slices.Contains(h.Aliases, kind) {
			return h, true
		}
	}
	return HarnessSpec{}, false
}

// SpawnFor is how a harness kind (from Harness) is launched; zero when unknown.
func SpawnFor(kind string) SpawnSpec {
	h, _ := kindSpec(kind)
	return h.Spawn
}

// Efforts are the levels the harness name accepts: the only list validation, dispatch and the web use. nil: none.
func Efforts(name string) []string {
	if name == "" {
		return nil
	}
	list, _ := LoadHarnesses()
	for _, h := range list {
		if h.Name == name && h.Efforts != nil {
			return h.Efforts
		}
	}
	return kindEfforts(Harness(name))
}

// EffortMap is every pickable harness with its levels, never nil, for the web.
func EffortMap() map[string][]string {
	out := map[string][]string{}
	for _, name := range HarnessNames() {
		out[name] = append([]string{}, Efforts(name)...)
	}
	return out
}

// KnownEffort reports whether some pickable harness accepts level: a tier's
// effort is a fallback for candidates, so it only needs to be a real level.
func KnownEffort(level string) bool {
	for _, name := range HarnessNames() {
		if slices.Contains(Efforts(name), level) {
			return true
		}
	}
	return false
}

// registry is the built-in list, in pick order: what LoadHarnesses returns
// without a harnesses.yml. Register adds to it; only init code and tests call it.
var (
	registry = []HarnessSpec{
		{Name: "claude", Aliases: []string{"claude-api"}, AgentDir: ".claude/agents", Color: "agent_claude",
			Levels: []string{"low", "medium", "high", "xhigh", "max"}, Quota: "claude", EffortArgs: []string{"--effort", "{effort}"},
			Spawn: SpawnSpec{NativeRole: []string{"--agent"}, InlineFlag: "--agents", SystemPrompt: "--append-system-prompt", SkillPlugin: true, Chat: true},
			Install: InstallSpec{Detect: []string{".claude", "claude"}, Hooks: ".claude/settings.json", Skills: ".claude/skills", CodeMode: true,
				MCP:  MCPReg{CLI: "claude", Add: []string{"-s", "user"}},
				Rtk:  RtkWiring{Args: []string{"-g", "--auto-patch"}, Check: ".claude/settings.json", Needle: "rtk hook claude"},
				Note: "Code Mode is on globally (env in ~/.claude/settings.json). Claude asks for consent once: answer it yourself in the first claude session. Opt out: set CLAUDE_CODE_EXPERIMENTAL_CODE_MODE=0 in that env; tagent then leaves it alone."}},
		{Name: "codex", AgentDir: ".codex/agents", Color: "agent_codex",
			Levels: []string{"none", "minimal", "low", "medium", "high", "xhigh", "max"}, Quota: "codex", EffortArgs: []string{"-c", `model_reasoning_effort="{effort}"`},
			Spawn: SpawnSpec{DeveloperInstr: true, RoleHome: true},
			Install: InstallSpec{Detect: []string{".codex", "codex"}, Hooks: ".codex/hooks.json", Skills: ".codex/skills",
				MCP:  MCPReg{CLI: "codex"},
				Rtk:  RtkWiring{Args: []string{"-g", "--codex"}, Check: ".codex/AGENTS.md", Needle: "RTK.md"},
				Note: "Codex runs hooks only when its hooks feature is enabled in your version — if status stays 'unknown', the screen scraper still covers it."}},
		{Name: "opencode", AgentDir: ".opencode/agents", Color: "agent_opencode",
			// OpenCode v2 discovers both directories, but only treats `plugins/`
			// as V2. Older tagent installs wrote the V1 plugin to `plugin/`;
			// remove that file so v2 can't load the stale, rejected copy.
			Spawn: SpawnSpec{NativeRole: []string{"mini", "--agent"}, NativeFirst: true, InlineEnv: "OPENCODE_CONFIG_CONTENT"},
			Install: InstallSpec{Detect: []string{".config/opencode", "opencode"},
				File: ".config/opencode/plugins/tagent.js", Plugin: "opencode", Legacy: []string{".config/opencode/plugin/tagent.js"},
				Instr: ".config/opencode/AGENTS.md",
				MCP:   MCPReg{File: ".config/opencode/opencode.json", Key: "mcp", Shape: "command-array"},
				Rtk:   RtkWiring{Args: []string{"-g", "--opencode", "--auto-patch"}, Plugin: RtkOpenCodePlugin, Check: RtkOpenCodePlugin}}},
		{Name: "gemini", Color: "agent_gemini",
			Install: InstallSpec{Detect: []string{".gemini", "gemini"}, Instr: ".gemini/GEMINI.md",
				MCP:     MCPReg{File: ".gemini/settings.json", Key: "mcpServers"},
				Note:    "status comes from screen detection",
				RtkSkip: "rtk skipped: `rtk init --gemini` overwrites GEMINI.md, and uninstall deletes it"}},
		{Name: "pi", Color: "agent_pi", Levels: []string{"off", "minimal", "low", "medium", "high", "xhigh", "max"}, EffortArgs: []string{"--thinking", "{effort}"},
			Spawn: SpawnSpec{SystemPrompt: "--append-system-prompt", SkillFlag: "--skill", NoSkills: "--no-skills", Chat: true},
			Install: InstallSpec{Detect: []string{".pi", "pi"}, File: ".pi/agent/extensions/tagent.ts", Plugin: "pi", Skills: ".pi/agent/skills",
				MCP:  MCPReg{File: ".pi/agent/mcp.json", Key: "mcpServers"},
				Note: "MCP needs the pi-mcp-adapter extension (pi install npm:pi-mcp-adapter)",
				Rtk:  RtkWiring{Args: []string{"-g", "--agent", "pi", "--auto-patch"}, Check: ".pi/agent/extensions/rtk.ts"}}},
		{Name: "copilot", Color: "agent_copilot",
			Install: InstallSpec{Detect: []string{".copilot", "copilot"}, Instr: ".copilot/copilot-instructions.md",
				MCP:  MCPReg{File: ".copilot/mcp-config.json", Key: "mcpServers", Shape: "copilot"},
				Note: "status comes from screen detection",
				Rtk:  RtkWiring{Args: []string{"-g", "--copilot", "--auto-patch"}, Check: ".copilot/hooks/rtk-rewrite.json"}}},
		{Name: "amp", Color: "agent_amp",
			Install: InstallSpec{Detect: []string{".config/amp", "amp"}, Instr: ".config/amp/AGENTS.md",
				MCP:     MCPReg{File: ".config/amp/settings.json", Key: "amp.mcpServers"},
				Note:    "status comes from screen detection",
				RtkSkip: "rtk unsupported by amp"}},
	}

	// detectedOnly are agent labels the app shows but cannot launch: they are not
	// pickable (HarnessNames), only recognised in panes and on screen.
	detectedOnly = []HarnessSpec{
		{Name: "antigravity", Color: "agent_antigravity"},
		{Name: "cursor-agent", Color: "agent_cursor", Scraped: true},
		{Name: "aider", Color: "agent_aider", Scraped: true},
	}
)

// Agent is the entry of an agent label: a registered harness or a detected-only
// agent, by exact name. Aliases do not count; callers map them first.
func Agent(name string) (HarnessSpec, bool) {
	for _, list := range [][]HarnessSpec{registry, detectedOnly} {
		for _, h := range list {
			if h.Name == name {
				return h, true
			}
		}
	}
	return HarnessSpec{}, false
}

// ScrapeLabel maps a process name to the agent label the screen scraper reports.
func ScrapeLabel(process string) (string, bool) {
	for _, h := range registry {
		if h.Name == process {
			return h.Name, true
		}
	}
	for _, h := range detectedOnly {
		if h.Scraped && h.Name == process {
			return h.Name, true
		}
	}
	return "", false
}

// Register adds h to the built-in list and returns the func that removes it.
// A harnesses.yml still replaces the whole list. Panics on a duplicate name.
func Register(h HarnessSpec) (undo func()) {
	if _, ok := Agent(h.Name); ok {
		panic("roles: harness registered twice: " + h.Name)
	}
	registry = append(registry, h)
	return func() { registry = slices.DeleteFunc(registry, func(e HarnessSpec) bool { return e.Name == h.Name }) }
}

// Registered is the built-in and registered list in pick order, as LoadHarnesses
// returns it without a harnesses.yml. Install reads the table through it.
func Registered() []HarnessSpec { return slices.Clone(registry) }

// QuotaFor is the usage quota a harness name draws on (see HarnessSpec.Quota); "" none.
// Its model is the one exception to the table: a pi model on openai-codex draws on codex.
func QuotaFor(name, model string) string {
	kind := Harness(name)
	if kind == "pi" && strings.HasPrefix(model, "openai-codex/") {
		return "codex"
	}
	h, _ := Agent(kind)
	return h.Quota
}

// IsQuota reports whether name is the quota of some built-in harness.
func IsQuota(name string) bool {
	for _, h := range registry {
		if h.Quota != "" && h.Quota == name {
			return true
		}
	}
	return false
}

// QuotaRows reports the built-in provider quotas ("claude", "codex") the
// configured harnesses use. A provider is configured when an entry of that kind
// has no env (env means another account, as in routing); it is shown when a
// configured entry does not set hide_quota. Without harnesses.yml the built-in
// list applies, so both are configured and shown.
func QuotaRows() (configured, shown map[string]bool) {
	configured, shown = map[string]bool{}, map[string]bool{}
	list, _ := LoadHarnesses()
	for _, h := range list {
		spec, _ := Agent(harnessKind(list, h.Name))
		if spec.Quota == "" || len(h.Env) > 0 {
			continue
		}
		configured[spec.Quota] = true
		if !h.HideQuota {
			shown[spec.Quota] = true
		}
	}
	return configured, shown
}

// EffortFlags is the argv that passes level to a command of this name, nil when it takes none.
func EffortFlags(name, level string) []string {
	h, _ := Agent(Harness(name))
	if h.EffortArgs == nil {
		return nil
	}
	out := slices.Clone(h.EffortArgs)
	for i := range out {
		out[i] = strings.ReplaceAll(out[i], "{effort}", level)
	}
	return out
}

// LoadHarnesses reads ~/.config/tagent/harnesses.yml; a missing or empty file
// means the built-in list. On error it still returns the built-ins, so lists
// keep working while a launch reports the error. Global only: a repository
// must not be able to add launch flags.
func LoadHarnesses() ([]HarnessSpec, error) {
	def := slices.Clone(registry)
	path := filepath.Join(apppath.ConfigDir(), "harnesses.yml")
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return def, nil
	}
	if err != nil {
		return def, err
	}
	var file struct {
		Harnesses []HarnessSpec `yaml:"harnesses"`
	}
	if err := yaml.Unmarshal(data, &file); err != nil {
		return def, fmt.Errorf("%s: %w", path, err)
	}
	home, _ := os.UserHomeDir()
	for _, h := range file.Harnesses {
		if h.Name == "" {
			return def, fmt.Errorf("%s: every harness needs a name", path)
		}
		if len(h.Efforts) > 0 && kindEfforts(kindOf(cmp.Or(h.Command, h.Name))) == nil {
			return def, fmt.Errorf("%s: %s: efforts need a claude, codex or pi command", path, h.Name)
		}
		for _, level := range h.Efforts {
			if !effortName.MatchString(level) {
				return def, fmt.Errorf("%s: %s: bad effort %q", path, h.Name, level)
			}
		}
		for k, v := range h.Env {
			if !envName.MatchString(k) {
				return def, fmt.Errorf("%s: bad env name %q", path, k)
			}
			// ponytail: ~ is this machine's home, also for a remote or docker launch.
			if rest, ok := strings.CutPrefix(v, "~/"); ok {
				h.Env[k] = filepath.Join(home, rest)
			}
		}
	}
	if len(file.Harnesses) == 0 {
		return def, nil
	}
	return file.Harnesses, nil
}

// HarnessNames is the pickable list, in file order.
func HarnessNames() []string {
	list, _ := LoadHarnesses()
	names := make([]string, len(list))
	for i, h := range list {
		names[i] = h.Name
	}
	return names
}

// KnownHarness reports whether name is in the pickable list: the only list that
// routing, agent definitions and the web accept. Without harnesses.yml it is the built-ins.
func KnownHarness(name string) bool {
	return slices.Contains(HarnessNames(), name)
}

// ResolveHarness turns a picked harness (a configured name, or a command) into
// its entry; Command is always set, to name itself when nothing else applies.
func ResolveHarness(name string) (HarnessSpec, error) {
	list, err := LoadHarnesses()
	if err != nil {
		return HarnessSpec{}, err
	}
	for _, want := range []string{name, filepath.Base(name)} {
		for _, h := range list {
			if h.Name == want {
				h.Command = cmp.Or(h.Command, name)
				return h, nil
			}
		}
	}
	return HarnessSpec{Name: name, Command: name}, nil
}

// EnvAssignments are the entry's environment as sorted KEY=value words.
func (h HarnessSpec) EnvAssignments() []string {
	var out []string
	for _, k := range slices.Sorted(maps.Keys(h.Env)) {
		out = append(out, k+"="+h.Env[k])
	}
	return out
}
