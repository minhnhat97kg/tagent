package install

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"tagent/internal/roles"
)

func testEnv(t *testing.T) env {
	return env{home: t.TempDir(), bin: "/opt/tagent/bin/tagent", hookScript: "/opt/tagent/assets/hook.sh", out: &bytes.Buffer{},
		run: func(string, ...string) error { return nil }}
}

// MCP: CLI harnesses get remove+add, JSON harnesses an entry that keeps
// other servers and goes away on uninstall.
func TestMCPRegister(t *testing.T) {
	e := testEnv(t)
	var calls []string
	e.run = func(name string, args ...string) error {
		calls = append(calls, name+" "+strings.Join(args, " "))
		return nil
	}
	if err := e.setMCP(roles.MCPReg{CLI: "claude", Add: []string{"-s", "user"}}, true); err != nil {
		t.Fatal(err)
	}
	want := []string{"claude mcp remove -s user tagent", "claude mcp add -s user tagent -- /opt/tagent/bin/tagent mcp"}
	if strings.Join(calls, "|") != strings.Join(want, "|") {
		t.Fatalf("calls = %q", calls)
	}

	h, _ := find("opencode")
	cfg := e.path(h.MCP.File)
	os.MkdirAll(filepath.Dir(cfg), 0o755)
	os.WriteFile(cfg, []byte(`{"mcp":{"other":{"type":"local"}}}`), 0o644)
	if err := e.setMCP(h.MCP, true); err != nil {
		t.Fatal(err)
	}
	m := readJSON(t, cfg)["mcp"].(map[string]any)
	got := m["tagent"].(map[string]any)["command"].([]any)
	if m["other"] == nil || got[0] != e.bin || got[1] != "mcp" {
		t.Fatalf("mcp = %v", m)
	}
	if err := e.setMCP(h.MCP, false); err != nil {
		t.Fatal(err)
	}
	if m := readJSON(t, cfg)["mcp"].(map[string]any); m["tagent"] != nil || m["other"] == nil {
		t.Fatalf("after uninstall mcp = %v", m)
	}
}

func readJSON(t *testing.T, path string) map[string]any {
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	m := map[string]any{}
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

// Install replaces stale tagent hooks (older install path), keeps the
// user's own hooks and settings, backs the file up, and uninstall removes
// exactly what install added.
func TestClaudeHooksMergeAndUninstall(t *testing.T) {
	e := testEnv(t)
	cfg := e.path(".claude/settings.json")
	os.MkdirAll(filepath.Dir(cfg), 0o755)
	os.WriteFile(cfg, []byte(`{
  "theme": "dark",
  "hooks": {
    "Stop": [
      {"matcher": "", "hooks": [{"type": "command", "command": "notify-send done"}]},
      {"matcher": "", "hooks": [{"type": "command", "command": "bash '/old/place/assets/hook.sh' claude stop"}]}
    ]
  }
}`), 0o600)
	h, _ := find("claude")

	for i := 0; i < 2; i++ { // twice: must be idempotent
		if err := e.install(h); err != nil {
			t.Fatal(err)
		}
	}
	got := readJSON(t, cfg)
	if got["theme"] != "dark" {
		t.Error("unrelated settings must survive")
	}
	stop := got["hooks"].(map[string]any)["Stop"].([]any)
	if len(stop) != 2 {
		t.Fatalf("Stop hooks = %d, want 2 (user's + ours, stale one replaced): %v", len(stop), stop)
	}
	b, _ := json.Marshal(stop)
	if strings.Contains(string(b), "/old/place") || !strings.Contains(string(b), "/opt/tagent/assets/hook.sh") || !strings.Contains(string(b), "notify-send") {
		t.Errorf("Stop hooks = %s", b)
	}
	if _, err := os.Stat(cfg + ".tagent.bak"); err != nil {
		t.Error("original must be backed up")
	}
	if _, err := os.Stat(e.path(".claude/skills/tagent/SKILL.md")); !os.IsNotExist(err) {
		t.Error("install must not write the skill: agents load it from the tagent MCP")
	}

	if err := e.uninstall(h); err != nil {
		t.Fatal(err)
	}
	got = readJSON(t, cfg)
	hooks := got["hooks"].(map[string]any)
	if len(hooks) != 1 || len(hooks["Stop"].([]any)) != 1 {
		t.Errorf("after uninstall only the user's hook must remain, got %v", hooks)
	}
	if _, err := os.Stat(e.path(".claude/skills/tagent")); !os.IsNotExist(err) {
		t.Error("skill must be removed")
	}
}

// Install writes no instruction block; uninstall removes one that an earlier install left.
func TestInstructionBlockLeftByOldInstallIsRemoved(t *testing.T) {
	e := testEnv(t)
	path := e.path(".gemini/GEMINI.md")
	os.MkdirAll(filepath.Dir(path), 0o755)
	legacy := "# My rules\nbe nice\n\n" + blockBegin + "\nold skill text\n" + blockEnd + "\n"
	os.WriteFile(path, []byte(legacy), 0o644)
	h, _ := find("gemini")

	e.install(h)
	if b, _ := os.ReadFile(path); string(b) != legacy {
		t.Fatalf("install must not change the file:\n%s", b)
	}
	e.uninstall(h)
	b, _ := os.ReadFile(path)
	if strings.Contains(string(b), "tagent") || !strings.Contains(string(b), "be nice") {
		t.Fatalf("after uninstall:\n%s", b)
	}
}

func TestInstallNoLongerWritesSkill(t *testing.T) {
	e := testEnv(t)
	for _, name := range []string{"claude", "gemini"} {
		h, _ := find(name)
		e.install(h)
	}
	if _, err := os.Stat(e.path(".claude/skills/tagent/SKILL.md")); !os.IsNotExist(err) {
		t.Fatalf("claude skill written: %v", err)
	}
	if _, err := os.Stat(e.path(".gemini/GEMINI.md")); !os.IsNotExist(err) {
		t.Fatalf("instruction file written: %v", err)
	}
}

func TestPluginsPointAtBinary(t *testing.T) {
	e := testEnv(t)
	for _, name := range []string{"pi", "opencode"} {
		h, _ := find(name)
		if err := e.install(h); err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(e.path(h.File))
		if err != nil || !strings.Contains(string(b), `"/opt/tagent/bin/tagent"`) {
			t.Errorf("%s plugin must call the binary by absolute path:\n%s", name, b)
		}
	}
}

func TestPiReportsLifecycleInOrder(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is required to exercise the Pi extension")
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, `fake "agent`)
	if err := os.WriteFile(bin, []byte("#!/bin/sh\n[ \"$2\" = running ] && sleep 0.2\nprintf '%s\\n' \"$2\" >> \"$REPORT_LOG\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	e := testEnv(t)
	e.bin = bin
	plugin := filepath.Join(dir, "plugin.mjs")
	if err := os.WriteFile(plugin, []byte(e.pluginSource("pi")), 0o600); err != nil {
		t.Fatal(err)
	}
	driver := `import extension from './plugin.mjs';
const handlers = {};
extension({on: (name, fn) => handlers[name] = fn});
handlers.session_start({}, {mode: 'tui', isIdle: () => true});
handlers.agent_start();
handlers.agent_settled({}, {isIdle: () => true});
await new Promise(resolve => setTimeout(resolve, 1000));
`
	driverPath := filepath.Join(dir, "driver.mjs")
	if err := os.WriteFile(driverPath, []byte(driver), 0o600); err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(dir, "reports")
	cmd := exec.Command(node, driverPath)
	cmd.Env = append(os.Environ(), "TMUX_PANE=%1", "REPORT_LOG="+log)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("extension: %v: %s", err, out)
	}
	got, err := os.ReadFile(log)
	if err != nil || string(got) != "idle\nrunning\nidle\n" {
		t.Fatalf("reports = %q, err = %v", got, err)
	}
}

func TestOpenCodePluginUsesV2DirAndRemovesLegacy(t *testing.T) {
	e := testEnv(t)
	h, _ := find("opencode")
	if h.File != ".config/opencode/plugins/tagent.js" {
		t.Fatalf("opencode plugin path = %q, want the V2 plugins/ directory", h.File)
	}

	// An older tagent wrote the V1 plugin into plugin/ (singular).
	legacy := e.path(".config/opencode/plugin/tagent.js")
	if err := os.MkdirAll(filepath.Dir(legacy), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(legacy, []byte("// V1 plugin"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := e.install(h); err != nil {
		t.Fatal(err)
	}
	installed := e.path(".config/opencode/plugins/tagent.js")
	b, err := os.ReadFile(installed)
	if err != nil {
		t.Fatalf("V2 plugin must be installed: %v", err)
	}
	for _, want := range []string{`export default`, `id: "tagent"`, `async setup(ctx)`, `ctx.event.subscribe`, `ctx.session.hook`, `ctx.tool.hook`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("installed plugin missing %q", want)
		}
	}
	if _, err := os.Stat(legacy); !os.IsNotExist(err) {
		t.Error("legacy V1 plugin at plugin/tagent.js must be removed on install")
	}

	// Uninstall removes both the V2 file and a legacy file that reappeared.
	if err := os.MkdirAll(filepath.Dir(legacy), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(legacy, []byte("// V1 plugin"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := e.uninstall(h); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{installed, legacy} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Errorf("%s must be removed on uninstall", p)
		}
	}
}

func TestDryRunWritesNothing(t *testing.T) {
	e := testEnv(t)
	e.dry = true
	for _, h := range harnesses() {
		if err := e.install(h); err != nil {
			t.Fatal(err)
		}
	}
	entries, _ := os.ReadDir(e.home)
	if len(entries) != 0 {
		t.Errorf("dry run wrote %v", entries)
	}
}

func TestSetBlockReplacesOldNamedBlock(t *testing.T) {
	old := "keep\n<!-- tmux-agent:begin (managed by `tmux-agent install`) -->\nold\n<!-- tmux-agent:end -->\n"
	got := setBlock(old, "new")
	if strings.Contains(got, "tmux-agent") || !strings.Contains(got, "new") || !strings.HasPrefix(got, "keep") || strings.Count(got, blockBegin) != 1 {
		t.Fatalf("%q", got)
	}
}

// Install order is the historical one, not the registry's pick order, so
// `tagent install` output and the harness list do not change.
func TestInstallOrderIsHistorical(t *testing.T) {
	want := []string{"claude", "codex", "pi", "opencode", "gemini", "copilot", "amp"}
	if got := Names(); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("Names = %v, want %v", got, want)
	}
}

// A harness registered later is installed after the historical ones, in registry order.
func TestUnlistedHarnessInstallsLast(t *testing.T) {
	undo := roles.Register(roles.HarnessSpec{Name: "fake-order"})
	defer undo()
	got := Names()
	if len(got) == 0 || got[len(got)-1] != "fake-order" {
		t.Fatalf("Names = %v, want fake-order last", got)
	}
}

// A registered harness is seen by install: listed, found by name, and wired from its spec.
func TestRegisteredHarnessInstallSeesIt(t *testing.T) {
	undo := roles.Register(roles.HarnessSpec{Name: "fake-inst", Install: roles.InstallSpec{Detect: []string{".fake-inst"}, Instr: ".fake-inst/AGENTS.md"}})
	defer undo()
	if !strings.Contains(strings.Join(Names(), ","), "fake-inst") {
		t.Fatalf("Names = %v", Names())
	}
	h, ok := find("fake-inst")
	if !ok || h.Instr != ".fake-inst/AGENTS.md" {
		t.Fatalf("find = %+v %v", h, ok)
	}
}
