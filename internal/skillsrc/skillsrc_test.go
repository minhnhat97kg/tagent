package skillsrc

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func testEnv(t *testing.T) Env {
	t.Helper()
	return Env{Root: t.TempDir(), Home: t.TempDir(), Bin: "/opt/tagent", CatalogBase: "http://127.0.0.1:1", CacheDir: filepath.Join(t.TempDir(), "cache")}
}

func writeSkill(t *testing.T, dir, name, desc, body string) {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.MkdirAll(p, 0o700); err != nil {
		t.Fatal(err)
	}
	text := "---\nname: " + name + "\ndescription: " + desc + "\n---\n" + body + "\n"
	if err := os.WriteFile(filepath.Join(p, "SKILL.md"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func names(entries []Entry) map[string]Entry {
	out := map[string]Entry{}
	for _, e := range entries {
		out[e.Name] = e
	}
	return out
}

// List never touches the network: the catalog base here is unreachable.
func TestSkillListBuiltin(t *testing.T) {
	e := testEnv(t)
	entries, warnings := e.List()
	got := names(entries)
	if len(warnings) != 0 {
		t.Fatalf("warnings: %v", warnings)
	}
	if got["tagent"].Source != SourceBuiltin || got["pdf"].Source != SourceCatalog || got["pdf"].Cached {
		t.Fatalf("entries: %+v", got)
	}
	for i := 1; i < len(entries); i++ {
		if entries[i-1].Name > entries[i].Name {
			t.Fatal("not sorted")
		}
	}
}

func TestSkillListCustom(t *testing.T) {
	e := testEnv(t)
	writeSkill(t, filepath.Join(e.Root, ".tasks", "skills"), "demo", "Demo skill.", "Do the demo.")
	writeSkill(t, filepath.Join(e.Home, ".config", "tagent", "skills"), "mine", "My skill.", "Mine body.")
	entries, _ := e.List()
	got := names(entries)
	if got["demo"].Source != SourceProject || got["mine"].Source != SourceUser || got["demo"].Description != "Demo skill." {
		t.Fatalf("entries: %+v", got)
	}
	text, err := e.Show("demo")
	if err != nil || !strings.HasPrefix(text, "source: project\n\n") || !strings.Contains(text, "Do the demo.") {
		t.Fatalf("show: %q %v", text, err)
	}
	text, err = e.Show("mine")
	if err != nil || !strings.HasPrefix(text, "source: user\n\n") {
		t.Fatalf("show user: %q %v", text, err)
	}
}

func TestLibrarySkillsAreProjectSkills(t *testing.T) {
	e := testEnv(t)
	writeSkill(t, filepath.Join(e.Root, ".tasks", "library", "skills"), "lib", "From the library.", "Lib body.")
	if text, err := e.Show("lib"); err != nil || !strings.Contains(text, "Lib body.") {
		t.Fatalf("show: %q %v", text, err)
	}
}

// A project skill beats a user skill of the same name, and beats the built-in one.
func TestSkillListClash(t *testing.T) {
	e := testEnv(t)
	writeSkill(t, filepath.Join(e.Root, ".tasks", "skills"), "demo", "Project.", "project body")
	writeSkill(t, filepath.Join(e.Home, ".config", "tagent", "skills"), "demo", "User.", "user body")
	writeSkill(t, filepath.Join(e.Home, ".config", "tagent", "skills"), "tagent", "User copy.", "user tagent")
	entries, warnings := e.List()
	count := 0
	for _, en := range entries {
		if en.Name == "demo" {
			count++
			if en.Source != SourceProject {
				t.Fatalf("demo from %s", en.Source)
			}
		}
	}
	if count != 1 {
		t.Fatalf("demo listed %d times", count)
	}
	if !strings.Contains(strings.Join(warnings, "\n"), `skill "demo"`) || !strings.Contains(strings.Join(warnings, "\n"), `skill "tagent" in`) || !strings.Contains(strings.Join(warnings, "\n"), "is ignored: the built-in one is used") {
		t.Fatalf("warnings: %v", warnings)
	}
	if text, _ := e.Show("tagent"); !strings.HasPrefix(text, "source: builtin\n\n") {
		t.Fatalf("tagent: %q", text)
	}
}

func TestSkillListEmpty(t *testing.T) {
	e := testEnv(t)
	entries, warnings := e.List()
	got := names(entries)
	if len(warnings) != 0 || got["tagent"].Source != SourceBuiltin {
		t.Fatalf("empty: %+v %v", got, warnings)
	}
}

func TestSkillShowBuiltin(t *testing.T) {
	e := testEnv(t)
	text, err := e.Show("tagent")
	if err != nil || !strings.HasPrefix(text, "source: builtin\n\n") || strings.Contains(text, "{{BIN}}") {
		t.Fatalf("builtin: %q %v", text, err)
	}
}

func TestSkillListMalformed(t *testing.T) {
	e := testEnv(t)
	dir := filepath.Join(e.Root, ".tasks", "skills")
	writeSkill(t, dir, "good", "Fine.", "ok")
	writeSkill(t, dir, "bad", "Bad name.", "x")
	os.WriteFile(filepath.Join(dir, "bad", "SKILL.md"), []byte("---\nname: bad/name\n---\n"), 0o600)
	os.MkdirAll(filepath.Join(dir, "nofile"), 0o700)
	entries, warnings := e.List()
	got := names(entries)
	if _, ok := got["good"]; !ok {
		t.Fatal("good skill missing")
	}
	if _, ok := got["bad"]; ok {
		t.Fatal("malformed skill listed")
	}
	if len(warnings) != 2 {
		t.Fatalf("warnings: %v", warnings)
	}
}

func TestSkillShowUnknown(t *testing.T) {
	e := testEnv(t)
	writeSkill(t, filepath.Join(e.Root, ".tasks", "skills"), "demo", "Demo.", "x")
	_, err := e.Show("demo2")
	if err == nil || !strings.Contains(err.Error(), `skill "demo2" not found`) || !strings.Contains(err.Error(), "similar: demo") {
		t.Fatalf("err: %v", err)
	}
	if _, err := e.Show("zzz"); err == nil || strings.Contains(err.Error(), "similar") {
		t.Fatalf("err: %v", err)
	}
}

func TestSkillShowTraversal(t *testing.T) {
	e := testEnv(t)
	secret := filepath.Join(e.Root, "secret")
	os.MkdirAll(secret, 0o700)
	os.WriteFile(filepath.Join(secret, "SKILL.md"), []byte("secret"), 0o600)
	for _, name := range []string{"../secret", "a/b", "..", "", "/etc/passwd", "a..b"} {
		if text, err := e.Show(name); err == nil {
			t.Fatalf("Show(%q) = %q, want error", name, text)
		}
	}
}

func TestSkillSearch(t *testing.T) {
	e := testEnv(t)
	writeSkill(t, filepath.Join(e.Root, ".tasks", "skills"), "release-notes", "Write changelog entries.", "x")
	if got := e.Search("CHANGELOG"); len(got) != 1 || got[0].Name != "release-notes" {
		t.Fatalf("description match: %+v", got)
	}
	if got := e.Search("pdf"); len(got) != 1 || got[0].Source != SourceCatalog {
		t.Fatalf("catalog match: %+v", got)
	}
	if got := e.Search("no such thing at all"); len(got) != 0 {
		t.Fatalf("unexpected: %+v", got)
	}
}

// catalogServer serves SKILL.md text for the catalog's pdf at its pinned commit and counts requests.
func catalogServer(t *testing.T, body string, status int) (*httptest.Server, *atomic.Int32, *[]string) {
	t.Helper()
	var n atomic.Int32
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n.Add(1)
		paths = append(paths, r.URL.Path)
		w.WriteHeader(status)
		w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv, &n, &paths
}

func catalogEnv(t *testing.T, srv *httptest.Server) Env {
	e := testEnv(t)
	e.CatalogBase = srv.URL
	e.Client = srv.Client()
	return e
}

const pdfBody = "---\nname: pdf\ndescription: x\n---\n# PDF\nRead PDFs."

func TestCatalogShowFetchesAtPinnedCommitAndCaches(t *testing.T) {
	srv, n, paths := catalogServer(t, pdfBody, http.StatusOK)
	e := catalogEnv(t, srv)
	text, err := e.Show("pdf")
	if err != nil || !strings.HasPrefix(text, "source: catalog\n\n") || !strings.Contains(text, "Read PDFs.") {
		t.Fatalf("first: %q %v", text, err)
	}
	if want := "/anthropics/skills/" + catalogRef("pdf") + "/skills/pdf/SKILL.md"; (*paths)[0] != want {
		t.Fatalf("fetched %s, want %s", (*paths)[0], want)
	}
	text, err = e.Show("pdf")
	if err != nil || !strings.HasPrefix(text, "source: catalog (cached)\n\n") || n.Load() != 1 {
		t.Fatalf("second: %q %v requests=%d", text, err, n.Load())
	}
	if entries, _ := e.List(); !names(entries)["pdf"].Cached {
		t.Fatal("list does not show the cached entry")
	}
}

func catalogRef(name string) string {
	item, _ := catalogItem(name)
	return item.Ref
}

func TestCatalogOffline(t *testing.T) {
	srv, _, _ := catalogServer(t, pdfBody, http.StatusOK)
	e := catalogEnv(t, srv)
	if _, err := e.Show("pdf"); err != nil {
		t.Fatal(err)
	}
	srv.Close()
	if text, err := e.Show("pdf"); err != nil || !strings.Contains(text, "(cached)") {
		t.Fatalf("offline cached: %q %v", text, err)
	}
	// Not cached and unreachable: the error names the repo.
	other := catalogEnv(t, srv)
	_, err := other.Show("docx")
	if err == nil || !strings.Contains(err.Error(), "anthropics/skills") {
		t.Fatalf("offline uncached: %v", err)
	}
	if entries, warnings := other.List(); len(entries) == 0 || len(warnings) != 0 {
		t.Fatal("list must still work offline")
	}
}

func TestCatalogRejectsBadResponses(t *testing.T) {
	cases := map[string]struct {
		body   string
		status int
	}{
		"not found": {"nope", http.StatusNotFound},
		"too large": {strings.Repeat("a", maxSkillBytes+1), http.StatusOK},
		"not utf8":  {"\xff\xfe\xfd", http.StatusOK},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			srv, _, _ := catalogServer(t, c.body, c.status)
			e := catalogEnv(t, srv)
			if _, err := e.Show("pdf"); err == nil {
				t.Fatal("want error")
			}
			if _, err := os.Stat(e.cacheFile(mustItem(t, "pdf"))); !os.IsNotExist(err) {
				t.Fatalf("rejected text was cached: %v", err)
			}
		})
	}
}

func mustItem(t *testing.T, name string) CatalogItem {
	t.Helper()
	item, ok := catalogItem(name)
	if !ok {
		t.Fatalf("no catalog item %s", name)
	}
	return item
}

func TestCatalogCorruptCacheIsFetchedAgain(t *testing.T) {
	srv, n, _ := catalogServer(t, pdfBody, http.StatusOK)
	e := catalogEnv(t, srv)
	file := e.cacheFile(mustItem(t, "pdf"))
	os.MkdirAll(filepath.Dir(file), 0o700)
	os.WriteFile(file, []byte("trunc"), 0o600)
	os.WriteFile(file+".sha256", []byte(digest([]byte("something else"))), 0o600)
	text, err := e.Show("pdf")
	if err != nil || !strings.Contains(text, "Read PDFs.") || n.Load() != 1 {
		t.Fatalf("corrupt cache: %q %v requests=%d", text, err, n.Load())
	}
	if b, _ := os.ReadFile(file); string(b) != pdfBody {
		t.Fatalf("cache not replaced: %q", b)
	}
}

func TestCatalogUnknownNameNeverFetches(t *testing.T) {
	srv, n, _ := catalogServer(t, pdfBody, http.StatusOK)
	e := catalogEnv(t, srv)
	if _, err := e.Show("https://example.com/evil"); err == nil {
		t.Fatal("arbitrary name fetched")
	}
	if _, err := e.Show("not-in-catalog"); err == nil || n.Load() != 0 {
		t.Fatalf("unknown catalog name: err=%v requests=%d", err, n.Load())
	}
}

func TestCatalogNoScriptFetch(t *testing.T) {
	srv, _, paths := catalogServer(t, pdfBody+"\nRun scripts/fill.py to fill forms.", http.StatusOK)
	e := catalogEnv(t, srv)
	text, err := e.Show("pdf")
	if err != nil || !strings.Contains(text, "scripts not installed; need user approval") {
		t.Fatalf("note missing: %q %v", text, err)
	}
	for _, p := range *paths {
		if !strings.HasSuffix(p, "/SKILL.md") {
			t.Fatalf("fetched %s", p)
		}
	}
}

func TestCheckRedirectStaysOnGitHub(t *testing.T) {
	ok := []string{"https://raw.githubusercontent.com/x", "https://github.com/x"}
	bad := []string{"https://evil.example/x", "https://raw.githubusercontent.com.evil.example/x"}
	for _, u := range ok {
		req, _ := http.NewRequest("GET", u, nil)
		if err := checkRedirect(req, nil); err != nil {
			t.Errorf("%s: %v", u, err)
		}
	}
	for _, u := range bad {
		req, _ := http.NewRequest("GET", u, nil)
		if err := checkRedirect(req, nil); err == nil {
			t.Errorf("%s allowed", u)
		}
	}
}
