package library

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fixture returns a fake home with a claude user skill "demo" and a project root.
func fixture(t *testing.T) (home, root string) {
	t.Helper()
	home, root = t.TempDir(), t.TempDir()
	skill := filepath.Join(home, ".claude", "skills", "demo")
	os.MkdirAll(filepath.Join(skill, "scripts"), 0700)
	os.WriteFile(filepath.Join(skill, "SKILL.md"), []byte("---\nname: demo\n---\nDemo body\n"), 0600)
	os.WriteFile(filepath.Join(skill, "scripts", "run.sh"), []byte("echo hi\n"), 0700)
	return home, root
}

func libraryFile(root, rel string) string {
	return filepath.Join(root, ".tasks", "library", rel)
}

func TestScanAbsentSources(t *testing.T) {
	cands, warnings, err := Scan(t.TempDir(), t.TempDir())
	if err != nil || len(cands) != 0 || len(warnings) != 0 {
		t.Fatalf("cands=%v warnings=%v err=%v", cands, warnings, err)
	}
}

func TestScanBadClaudeJSON(t *testing.T) {
	home, root := fixture(t)
	os.WriteFile(filepath.Join(home, ".claude.json"), []byte("{not json"), 0600)
	os.WriteFile(filepath.Join(root, ".mcp.json"), []byte(`{"mcpServers":{"fs":{"command":"fs-mcp"}}}`), 0600)
	cands, warnings, err := Scan(home, root)
	if err != nil {
		t.Fatal(err)
	}
	if len(warnings) != 1 || !strings.Contains(warnings[0], "not valid JSON") {
		t.Fatalf("warnings %v, want one JSON warning", warnings)
	}
	var names []string
	for _, c := range cands {
		names = append(names, c.Kind+":"+c.Name)
	}
	if strings.Join(names, ",") != "skill:demo,mcp:fs" {
		t.Fatalf("candidates %v", names)
	}
}

func TestImportSkillCopy(t *testing.T) {
	home, root := fixture(t)
	res, err := Import(home, root, []Selection{{Kind: "skill", Name: "demo"}}, false)
	if err != nil || res[0].Status != "imported" {
		t.Fatalf("res=%v err=%v", res, err)
	}
	for _, rel := range []string{"SKILL.md", filepath.Join("scripts", "run.sh")} {
		src, _ := os.ReadFile(filepath.Join(home, ".claude", "skills", "demo", rel))
		dst, err := os.ReadFile(libraryFile(root, filepath.Join("skills", "demo", rel)))
		if err != nil || string(src) != string(dst) {
			t.Fatalf("copy of %s differs: %v", rel, err)
		}
	}
	lib, err := Load(root)
	if err != nil || lib.Skills["demo"].Path == "" {
		t.Fatalf("library does not load the copy: %v %v", lib.Skills, err)
	}
	info, _ := os.Stat(libraryFile(root, filepath.Join("skills", "demo", "scripts", "run.sh")))
	if info.Mode().Perm()&0100 == 0 {
		t.Fatalf("executable bit lost: %v", info.Mode())
	}
}

func TestImportSkipsExisting(t *testing.T) {
	home, root := fixture(t)
	Import(home, root, []Selection{{Kind: "skill", Name: "demo"}}, false)
	os.WriteFile(libraryFile(root, "skills/demo/SKILL.md"), []byte("---\nname: demo\n---\nEdited by user\n"), 0600)
	res, err := Import(home, root, []Selection{{Kind: "skill", Name: "demo"}}, false)
	if err != nil || res[0].Status != "exists" {
		t.Fatalf("res=%v err=%v", res, err)
	}
	b, _ := os.ReadFile(libraryFile(root, "skills/demo/SKILL.md"))
	if !strings.Contains(string(b), "Edited by user") {
		t.Fatal("existing skill was overwritten without replace")
	}
}

func TestImportReplace(t *testing.T) {
	home, root := fixture(t)
	Import(home, root, []Selection{{Kind: "skill", Name: "demo"}}, false)
	os.WriteFile(libraryFile(root, "skills/demo/SKILL.md"), []byte("old"), 0600)
	res, err := Import(home, root, []Selection{{Kind: "skill", Name: "demo"}}, true)
	if err != nil || res[0].Status != "replaced" {
		t.Fatalf("res=%v err=%v", res, err)
	}
	b, _ := os.ReadFile(libraryFile(root, "skills/demo/SKILL.md"))
	if !strings.Contains(string(b), "Demo body") {
		t.Fatalf("replace did not restore the source: %q", b)
	}
}

func TestImportTwiceNoChange(t *testing.T) {
	home, root := fixture(t)
	Import(home, root, []Selection{{Kind: "skill", Name: "demo"}}, false)
	before, _ := os.ReadFile(libraryFile(root, "skills/demo/SKILL.md"))
	res, _ := Import(home, root, []Selection{{Kind: "skill", Name: "demo"}}, false)
	after, _ := os.ReadFile(libraryFile(root, "skills/demo/SKILL.md"))
	if res[0].Status != "exists" || string(before) != string(after) {
		t.Fatalf("second import changed the library: %v", res)
	}
}

func TestImportCopyFailureNoPartial(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root can read a 0000 file")
	}
	home, root := fixture(t)
	locked := filepath.Join(home, ".claude", "skills", "demo", "scripts", "locked.txt")
	os.WriteFile(locked, []byte("x"), 0000)
	t.Cleanup(func() { os.Chmod(locked, 0600) })
	res, _ := Import(home, root, []Selection{{Kind: "skill", Name: "demo"}}, false)
	if res[0].Status != "error" {
		t.Fatalf("res=%v, want error", res)
	}
	if _, err := os.Stat(libraryFile(root, "skills/demo")); !os.IsNotExist(err) {
		t.Fatal("failed copy left a partial skill directory")
	}
	entries, _ := os.ReadDir(libraryFile(root, "skills"))
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".import-") {
			t.Fatalf("temp dir left behind: %s", e.Name())
		}
	}
}

func TestImportMCPEnvRedacted(t *testing.T) {
	home, root := fixture(t)
	claude := `{"projects":{"` + root + `":{"mcpServers":{"gh":{"command":"gh-mcp","args":["--stdio"],"env":{"GITHUB_TOKEN":"ghp_secret123","PLAIN":"${OTHER}"}}}}}}`
	os.WriteFile(filepath.Join(home, ".claude.json"), []byte(claude), 0600)
	cands, _, _ := Scan(home, root)
	var note string
	for _, c := range cands {
		if c.Kind == "mcp" && c.Name == "gh" {
			note = c.Note
		}
	}
	if !strings.Contains(note, "GITHUB_TOKEN") {
		t.Fatalf("note %q does not name the variable to export", note)
	}
	res, err := Import(home, root, []Selection{{Kind: "mcp", Name: "gh"}}, false)
	if err != nil || res[0].Status != "imported" {
		t.Fatalf("res=%v err=%v", res, err)
	}
	b, _ := os.ReadFile(libraryFile(root, "mcp.yml"))
	if strings.Contains(string(b), "ghp_secret123") {
		t.Fatalf("literal token stored in mcp.yml:\n%s", b)
	}
	if !strings.Contains(string(b), "${GITHUB_TOKEN}") || !strings.Contains(string(b), "${OTHER}") {
		t.Fatalf("env refs missing:\n%s", b)
	}
	outJSON, _ := json.Marshal(res)
	if strings.Contains(string(outJSON), "ghp_secret123") {
		t.Fatal("token leaked in the import result")
	}
}

func TestImportMCPUnapproved(t *testing.T) {
	home, root := fixture(t)
	os.WriteFile(filepath.Join(root, ".mcp.json"), []byte(`{"mcpServers":{"fs":{"command":"fs-mcp"}}}`), 0600)
	if _, err := Import(home, root, []Selection{{Kind: "mcp", Name: "fs"}}, false); err != nil {
		t.Fatal(err)
	}
	lib, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	state := t.TempDir()
	ok, err := Approved(state, lib.Servers["fs"])
	if err != nil || ok {
		t.Fatalf("imported server approved=%v err=%v", ok, err)
	}
}

func TestImportUnknownName(t *testing.T) {
	home, root := fixture(t)
	res, err := Import(home, root, []Selection{{Kind: "skill", Name: "nope"}}, false)
	if err != nil || res[0].Status != "error" {
		t.Fatalf("res=%v err=%v", res, err)
	}
}

func TestAddServerNoSilentOverwrite(t *testing.T) {
	root := t.TempDir()
	s := Server{Name: "fs", Command: "a"}
	if _, err := AddServer(root, s, false); err != nil {
		t.Fatal(err)
	}
	s.Command = "b"
	if _, err := AddServer(root, s, false); err != ErrExists {
		t.Fatalf("err=%v, want ErrExists", err)
	}
	lib, _ := Load(root)
	if lib.Servers["fs"].Command != "a" {
		t.Fatal("server overwritten without replace")
	}
	if _, err := AddServer(root, s, true); err != nil {
		t.Fatal(err)
	}
	lib, _ = Load(root)
	if lib.Servers["fs"].Command != "b" {
		t.Fatal("replace did not write")
	}
}

func TestAddServerRefusesBrokenFile(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(libraryFile(root, ""), 0755)
	os.WriteFile(libraryFile(root, "mcp.yml"), []byte("servers: [\n"), 0644)
	if _, err := AddServer(root, Server{Name: "fs", Command: "a"}, false); err == nil {
		t.Fatal("AddServer rewrote a broken mcp.yml")
	}
	b, _ := os.ReadFile(libraryFile(root, "mcp.yml"))
	if string(b) != "servers: [\n" {
		t.Fatalf("broken file changed: %q", b)
	}
}

func TestAddServerRejectsBadInput(t *testing.T) {
	root := t.TempDir()
	for _, s := range []Server{
		{Name: "tagent", Command: "x"},
		{Name: "fs"},
		{Name: "bad name", Command: "x"},
		{Name: "fs", Command: "x", Env: map[string]string{"TOKEN": "literal"}},
	} {
		if _, err := AddServer(root, s, true); err == nil {
			t.Fatalf("accepted %+v", s)
		}
	}
}

func TestDefaultsInit(t *testing.T) {
	root := t.TempDir()
	res, err := AddDefaults(root, "---\nname: tagent\n---\nbody\n")
	if err != nil || len(res) != 2 || res[0].Status != "imported" || res[1].Status != "imported" {
		t.Fatalf("res=%v err=%v", res, err)
	}
	lib, _ := Load(root)
	if _, ok := lib.Skills["tagent"]; !ok {
		t.Fatal("tagent skill missing")
	}
	if _, ok := lib.Servers["playwright"]; !ok {
		t.Fatal("playwright server missing")
	}
}

func TestDefaultsSkipExisting(t *testing.T) {
	root := t.TempDir()
	AddServer(root, Server{Name: "playwright", Command: "mine"}, false)
	os.MkdirAll(libraryFile(root, "skills/tagent"), 0755)
	os.WriteFile(libraryFile(root, "skills/tagent/SKILL.md"), []byte("mine"), 0644)
	res, err := AddDefaults(root, "default")
	if err != nil || res[0].Status != "exists" || res[1].Status != "exists" {
		t.Fatalf("res=%v err=%v", res, err)
	}
	lib, _ := Load(root)
	if lib.Servers["playwright"].Command != "mine" {
		t.Fatal("default overwrote an existing server")
	}
	b, _ := os.ReadFile(libraryFile(root, "skills/tagent/SKILL.md"))
	if string(b) != "mine" {
		t.Fatal("default overwrote an existing skill")
	}
}

func TestDefaultsTwice(t *testing.T) {
	root := t.TempDir()
	AddDefaults(root, "body")
	before, _ := os.ReadFile(libraryFile(root, "mcp.yml"))
	res, _ := AddDefaults(root, "body")
	after, _ := os.ReadFile(libraryFile(root, "mcp.yml"))
	if res[0].Status != "exists" || res[1].Status != "exists" || string(before) != string(after) {
		t.Fatalf("second run changed files: %v", res)
	}
}

func TestDefaultsMCPNotApproved(t *testing.T) {
	root := t.TempDir()
	AddDefaults(root, "body")
	lib, _ := Load(root)
	ok, err := Approved(t.TempDir(), lib.Servers["playwright"])
	if err != nil || ok {
		t.Fatalf("default playwright approved=%v err=%v", ok, err)
	}
}

func TestImportMCPSecretArgBlocked(t *testing.T) {
	home, root := fixture(t)
	os.WriteFile(filepath.Join(root, ".mcp.json"), []byte(`{"mcpServers":{"gh":{"command":"gh-mcp","args":["--token","ghp_abc123secret"]}}}`), 0600)
	cands, _, _ := Scan(home, root)
	raw, _ := json.Marshal(cands)
	if strings.Contains(string(raw), "ghp_abc123secret") {
		t.Fatalf("scan output echoes the secret value: %s", raw)
	}
	res, err := Import(home, root, []Selection{{Kind: "mcp", Name: "gh"}}, false)
	if err != nil || res[0].Status != "error" {
		t.Fatalf("res=%v err=%v, want error", res, err)
	}
	if _, err := os.Stat(libraryFile(root, "mcp.yml")); !os.IsNotExist(err) {
		t.Fatal("secret-bearing server was written to mcp.yml")
	}
}

func TestScanSymlinkedSkillKeepsEntryName(t *testing.T) {
	home, root := fixture(t)
	real := t.TempDir()
	os.WriteFile(filepath.Join(real, "SKILL.md"), []byte("no name line\n"), 0600)
	os.Symlink(real, filepath.Join(home, ".claude", "skills", "linked"))
	cands, _, _ := Scan(home, root)
	for _, c := range cands {
		if c.Kind == "skill" && c.Name == "linked" && c.Err == "" {
			return
		}
	}
	t.Fatalf("symlinked skill not named by its entry: %+v", cands)
}
