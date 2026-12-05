package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"tagent/internal/exitcode"
	"testing"

	"tagent/internal/spawn"
	"tagent/internal/workplace"
)

func skillTestEnv(t *testing.T) string {
	t.Helper()
	t.Setenv("TMUX_AGENT_CONTEXT_DIR", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	return t.TempDir()
}

func writeBoard(t *testing.T, cwd, board string) {
	t.Helper()
	os.MkdirAll(filepath.Join(cwd, ".tasks"), 0o700)
	if err := os.WriteFile(filepath.Join(cwd, ".tasks", "board.yaml"), []byte(board), 0o600); err != nil {
		t.Fatal(err)
	}
}

// With no role, or a role that selects no skills, each harness's own skills are off.
func TestRoleArgsNoRoleSkillsOff(t *testing.T) {
	cwd := skillTestEnv(t)
	for agent, want := range map[string]string{"claude": "--disallowedTools=Skill", "pi": "--no-skills", "codex": "", "opencode": ""} {
		args, err := spawn.RoleArgs(spawn.Opts{Agent: agent, ConfigDir: cwd}, "")
		if err != nil {
			t.Fatal(err)
		}
		if (want == "" && len(args) != 0) || (want != "" && !slices.Contains(args, want)) {
			t.Errorf("%s with no role: %q, want %q", agent, args, want)
		}
	}
	writeBoard(t, cwd, "roles:\n  mcponly: {agent: claude, mcp: [tagent]}\n  none: {agent: pi, skills: []}\n")
	args, err := spawn.RoleArgs(spawn.Opts{Agent: "claude", ConfigDir: cwd}, "mcponly")
	if err != nil || !slices.Contains(args, "--disallowedTools=Skill") || !slices.Contains(args, "--strict-mcp-config") {
		t.Errorf("claude role without skills: %q %v", args, err)
	}
	args, err = spawn.RoleArgs(spawn.Opts{Agent: "pi", ConfigDir: cwd}, "none")
	if err != nil || !slices.Contains(args, "--no-skills") {
		t.Errorf("pi role with empty skills: %q %v", args, err)
	}
}

// A role that selects library skills loads only those: no switch-off flag.
func TestRoleArgsSelectedSkillsDropSwitchOff(t *testing.T) {
	cwd := skillTestEnv(t)
	os.MkdirAll(filepath.Join(cwd, ".tasks", "library", "skills", "demo"), 0o700)
	os.WriteFile(filepath.Join(cwd, ".tasks", "library", "skills", "demo", "SKILL.md"), []byte("---\nname: demo\n---\n"), 0o600)
	writeBoard(t, cwd, "roles:\n  reviewer: {agent: claude, skills: [demo]}\n")
	args, err := spawn.RoleArgs(spawn.Opts{Agent: "claude", ConfigDir: cwd}, "reviewer")
	if err != nil || slices.Contains(args, "--disallowedTools=Skill") || !slices.Contains(args, "--plugin-dir") {
		t.Fatalf("selected skills: %q %v", args, err)
	}
}

// A remote pane has no library skills: its selection is dropped, so native skills stay off.
func TestRoleArgsRemoteSkillsOff(t *testing.T) {
	cwd := skillTestEnv(t)
	os.MkdirAll(filepath.Join(cwd, ".tasks", "library", "skills", "demo"), 0o700)
	os.WriteFile(filepath.Join(cwd, ".tasks", "library", "skills", "demo", "SKILL.md"), []byte("---\nname: demo\n---\n"), 0o600)
	writeBoard(t, cwd, "roles:\n  reviewer: {agent: claude, skills: [demo]}\n")
	o := spawn.Opts{Agent: "claude", ConfigDir: cwd, Remote: workplace.Remote{Host: "box", Dir: "/w"}}
	args, err := spawn.RoleArgs(o, "reviewer")
	if err != nil || !slices.Contains(args, "--disallowedTools=Skill") || slices.Contains(args, "--plugin-dir") {
		t.Fatalf("remote: %q %v", args, err)
	}
}

// A codex launch whose role selects a missing skill fails: it never starts with native skills on.
func TestCodexHomeFailureAborts(t *testing.T) {
	o, base := codexFixture(t)
	writeBoard(t, o.ConfigDir, "roles:\n  bad: {agent: codex, skills: [nope]}\n")
	if home, err := spawn.CodexRoleHome(o, "bad", base); err == nil {
		t.Fatalf("launch home %q for a missing skill", home)
	}
}

func skillTestRequests(t *testing.T, wd string, reqs ...string) []map[string]any {
	t.Helper()
	var out bytes.Buffer
	if err := serveMCP(strings.NewReader(strings.Join(reqs, "\n")+"\n"), &out, wd); err != nil {
		t.Fatal(err)
	}
	var resps []map[string]any
	dec := json.NewDecoder(&out)
	for dec.More() {
		var m map[string]any
		if err := dec.Decode(&m); err != nil {
			t.Fatal(err)
		}
		resps = append(resps, m)
	}
	return resps
}

func mcpText(resp map[string]any) (string, bool) {
	if e, ok := resp["error"]; ok {
		return e.(map[string]any)["message"].(string), true
	}
	result := resp["result"].(map[string]any)
	content := result["content"].([]any)
	return content[0].(map[string]any)["text"].(string), result["isError"] == true
}

func TestSkillMCPToolsListShowSearch(t *testing.T) {
	skillTestEnv(t)
	wd := t.TempDir()
	dir := filepath.Join(wd, ".tasks", "skills", "demo")
	os.MkdirAll(dir, 0o700)
	os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte("---\nname: demo\ndescription: Demo for tests.\n---\nDo the demo.\n"), 0o600)
	resps := skillTestRequests(t, wd,
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"skill_list","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"skill_show","arguments":{"name":"demo"}}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"skill_show","arguments":{"name":"tagent"}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"skill_show","arguments":{"name":"missing"}}}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"skill_search","arguments":{"query":"tests"}}}`,
		`{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"skill_show","arguments":{"name":"../x"}}}`,
	)
	list, _ := mcpText(resps[0])
	if !strings.Contains(list, "demo [project] Demo for tests.") || !strings.Contains(list, "tagent [builtin]") || !strings.Contains(list, "pdf [catalog]") {
		t.Fatalf("list:\n%s", list)
	}
	if text, isErr := mcpText(resps[1]); isErr || !strings.Contains(text, "source: project") || !strings.Contains(text, "Do the demo.") {
		t.Fatalf("show demo: %q", text)
	}
	if text, _ := mcpText(resps[2]); !strings.Contains(text, "source: builtin") || strings.Contains(text, "{{BIN}}") {
		t.Fatalf("show builtin: %q", text)
	}
	if text, isErr := mcpText(resps[3]); !isErr || !strings.Contains(text, `skill "missing" not found`) {
		t.Fatalf("unknown: %q", text)
	}
	if text, _ := mcpText(resps[4]); !strings.HasPrefix(text, "demo [project]") {
		t.Fatalf("search: %q", text)
	}
	if text, isErr := mcpText(resps[5]); !isErr {
		t.Fatalf("traversal accepted: %q", text)
	}
}

func TestSkillCLI(t *testing.T) {
	skillTestEnv(t)
	wd := t.TempDir()
	t.Chdir(wd)
	var out, errb bytes.Buffer
	if code := cmdSkill([]string{"list"}, &out, &errb); code != exitcode.OK || !strings.Contains(out.String(), "tagent [builtin]") {
		t.Fatalf("list: %d %q %q", code, out.String(), errb.String())
	}
	out.Reset()
	if code := cmdSkill([]string{"show", "tagent"}, &out, &errb); code != exitcode.OK || !strings.HasPrefix(out.String(), "source: builtin") {
		t.Fatalf("show: %d %q", code, out.String())
	}
	out.Reset()
	if code := cmdSkill([]string{"search", "pdf"}, &out, &errb); code != exitcode.OK || !strings.Contains(out.String(), "pdf [catalog]") {
		t.Fatalf("search: %d %q", code, out.String())
	}
	if code := cmdSkill([]string{"show", "nope"}, &out, &errb); code != exitcode.Failure || !strings.Contains(errb.String(), "not found") {
		t.Fatalf("missing: %d %q", code, errb.String())
	}
	if code := cmdSkill([]string{"search"}, &out, &errb); code != exitcode.Usage {
		t.Fatalf("usage: %d", code)
	}
}
