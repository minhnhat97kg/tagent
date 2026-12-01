package web

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func libraryServer(t *testing.T) (*server, string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir := t.TempDir()
	skill := filepath.Join(home, ".claude", "skills", "demo")
	os.MkdirAll(skill, 0700)
	os.WriteFile(filepath.Join(skill, "SKILL.md"), []byte("---\nname: demo\n---\nDemo\n"), 0600)
	return &server{token: "secret", dir: dir}, dir
}

func TestWebLibraryPostMCPNoSilentOverwrite(t *testing.T) {
	s, _ := libraryServer(t)
	post := func(body string) int {
		return request(s, "POST", "/api/library", body, true).Code
	}
	if code := post(`{"type":"mcp","server":{"name":"fs","command":"a"}}`); code != http.StatusNoContent {
		t.Fatalf("first add: %d", code)
	}
	if code := post(`{"type":"mcp","server":{"name":"fs","command":"b"}}`); code != http.StatusConflict {
		t.Fatalf("overwrite without replace: %d, want 409", code)
	}
	if code := post(`{"type":"mcp","replace":true,"server":{"name":"fs","command":"b"}}`); code != http.StatusNoContent {
		t.Fatalf("replace: %d", code)
	}
	if code := post(`{"type":"mcp","server":{"name":"fs","command":"c","env":{"K":"literal"}}}`); code != http.StatusBadRequest {
		t.Fatalf("literal env value: %d, want 400", code)
	}
}

// The Settings page reads item.name; a skill encoded as "Name" rendered as a blank row.
func TestWebLibraryListSkillsLowercaseName(t *testing.T) {
	s, _ := libraryServer(t)
	w := request(s, "GET", "/api/library", "", true)
	// The web client only parses a JSON body when the content type says so; plain text left the page blank.
	for _, p := range []string{"/api/library", "/api/library/import"} {
		if ct := request(s, "GET", p, "", true).Header().Get("Content-Type"); !strings.Contains(ct, "json") {
			t.Fatalf("%s content type %q, want json", p, ct)
		}
	}
	var raw struct {
		Skills []map[string]any `json:"skills"`
	}
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &raw) != nil || len(raw.Skills) == 0 {
		t.Fatalf("list: %d %s", w.Code, w.Body)
	}
	for _, sk := range raw.Skills {
		if name, _ := sk["name"].(string); name == "" {
			t.Fatalf("skill has no lowercase name key: %v", sk)
		}
	}
}

func TestWebLibraryPostSkillStub(t *testing.T) {
	s, dir := libraryServer(t)
	if code := request(s, "POST", "/api/library", `{"type":"skill","skill":"mine"}`, true).Code; code != http.StatusNoContent {
		t.Fatalf("add skill: %d", code)
	}
	b, _ := os.ReadFile(filepath.Join(dir, ".tasks", "library", "skills", "mine", "SKILL.md"))
	if !strings.HasPrefix(string(b), "---\nname: mine\n") {
		t.Fatalf("SKILL.md lacks frontmatter: %q", b)
	}
	if code := request(s, "POST", "/api/library", `{"type":"skill","skill":"mine"}`, true).Code; code != http.StatusConflict {
		t.Fatalf("duplicate skill: %d, want 409", code)
	}
}

func TestWebLibraryImport(t *testing.T) {
	s, dir := libraryServer(t)
	w := request(s, "GET", "/api/library/import", "", true)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"name":"demo"`) {
		t.Fatalf("candidates: %d %s", w.Code, w.Body)
	}
	if code := request(s, "POST", "/api/library/import", `{"items":[{"kind":"skill","name":"demo"}]}`, false).Code; code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated import: %d", code)
	}
	w = request(s, "POST", "/api/library/import", `{"items":[{"kind":"skill","name":"demo"},{"kind":"skill","name":"nope"}]}`, true)
	var out struct {
		Results []struct {
			Name   string `json:"name"`
			Status string `json:"status"`
		} `json:"results"`
	}
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &out) != nil || len(out.Results) != 2 {
		t.Fatalf("import: %d %s", w.Code, w.Body)
	}
	if out.Results[0].Status != "imported" || out.Results[1].Status != "error" {
		t.Fatalf("results %+v", out.Results)
	}
	if _, err := os.Stat(filepath.Join(dir, ".tasks", "library", "skills", "demo", "SKILL.md")); err != nil {
		t.Fatalf("skill not copied: %v", err)
	}
}

func TestWebLibraryDefaults(t *testing.T) {
	s, dir := libraryServer(t)
	if code := request(s, "POST", "/api/library/defaults", "", false).Code; code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated defaults: %d", code)
	}
	w := request(s, "POST", "/api/library/defaults", "", true)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"name":"playwright"`) {
		t.Fatalf("defaults: %d %s", w.Code, w.Body)
	}
	if _, err := os.Stat(filepath.Join(dir, ".tasks", "library", "skills", "tagent", "SKILL.md")); err != nil {
		t.Fatalf("tagent skill missing: %v", err)
	}
}
