package web

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// png is a valid 1x1 transparent PNG.
var png, _ = base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII=")

func mediaServer(t *testing.T) (*server, http.Handler) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	s := &server{token: "secret"}
	return s, s.handler()
}

func mediaReq(h http.Handler, path string, cookie bool) *httptest.ResponseRecorder {
	r := httptest.NewRequest("GET", "/api/media?path="+path, nil)
	if cookie {
		r.AddCookie(&http.Cookie{Name: "tmux_agent", Value: "secret"})
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestMediaServesImage(t *testing.T) {
	_, h := mediaServer(t)
	dir := mediaDir()
	if err := os.MkdirAll(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "pic.png")
	if err := os.WriteFile(path, png, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "sub", "pic.png"), png, 0o644); err != nil {
		t.Fatal(err)
	}
	want := "data:image/png;base64," + base64.StdEncoding.EncodeToString(png)
	for _, q := range []string{"pic.png", "sub/pic.png", filepath.ToSlash(path)} {
		w := mediaReq(h, strings.ReplaceAll(q, "/", "%2F"), true)
		if w.Code != 200 {
			t.Fatalf("%s: %d %s", q, w.Code, w.Body.String())
		}
		var got struct{ URL string }
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || got.URL != want {
			t.Fatalf("%s: %q %v", q, got.URL, err)
		}
	}
}

func TestMediaExpandsHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	if err := os.MkdirAll(mediaDir(), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mediaDir(), "pic.png"), png, 0o644); err != nil {
		t.Fatal(err)
	}
	h := (&server{token: "secret"}).handler()
	w := mediaReq(h, "~%2F.config%2Ftagent%2Fmedia%2Fpic.png", true)
	if w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
}

func TestMediaRejectsEscapes(t *testing.T) {
	_, h := mediaServer(t)
	dir := mediaDir()
	if err := os.MkdirAll(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "sub", "pic.png"), png, 0o644); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "secret.png")
	if err := os.WriteFile(outside, png, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "link.png")); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{"", "..%2Fsecret.png", "sub%2F..%2F..%2Fsecret.png", strings.ReplaceAll(outside, "/", "%2F"), "link.png", "sub"} {
		if w := mediaReq(h, q, true); w.Code != http.StatusNotFound {
			t.Fatalf("%q: %d %s", q, w.Code, w.Body.String())
		}
	}
}

func TestMediaRejectsNonImageAndHuge(t *testing.T) {
	_, h := mediaServer(t)
	dir := mediaDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("hi"), 0o644); err != nil {
		t.Fatal(err)
	}
	if w := mediaReq(h, "notes.txt", true); w.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("text: %d %s", w.Code, w.Body.String())
	}
	f, err := os.Create(filepath.Join(dir, "huge.png"))
	if err != nil {
		t.Fatal(err)
	}
	f.Write(png)
	f.Truncate(maxUpload + 1)
	f.Close()
	if w := mediaReq(h, "huge.png", true); w.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("huge: %d %s", w.Code, w.Body.String())
	}
}

func TestMediaMissingDir(t *testing.T) {
	_, h := mediaServer(t)
	dir := mediaDir()
	if w := mediaReq(h, "pic.png", true); w.Code != http.StatusNotFound {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("media dir was created")
	}
}

func TestMediaNeedsAuth(t *testing.T) {
	_, h := mediaServer(t)
	if err := os.MkdirAll(mediaDir(), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mediaDir(), "pic.png"), png, 0o644); err != nil {
		t.Fatal(err)
	}
	if w := mediaReq(h, "pic.png", false); w.Code != http.StatusUnauthorized {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
}

func TestMediaServesVRM(t *testing.T) {
	_, h := mediaServer(t)
	dir := mediaDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	glb := append([]byte("glTF\x02\x00\x00\x00"), make([]byte, 1000)...)
	os.WriteFile(filepath.Join(dir, "m.vrm"), glb, 0o644)
	os.WriteFile(filepath.Join(dir, "bad.vrm"), []byte("not a model"), 0o644)
	w := mediaReq(h, "m.vrm", true)
	var got struct{ URL string }
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil || got.URL != "data:model/gltf-binary;base64,"+base64.StdEncoding.EncodeToString(glb) {
		t.Fatalf("vrm: %d %.80s", w.Code, w.Body.String())
	}
	if w := mediaReq(h, "bad.vrm", true); w.Code != 415 {
		t.Fatalf("bad vrm: %d", w.Code)
	}
	if w := mediaReq(h, "..%2Fm.vrm", true); w.Code != 404 {
		t.Fatalf("escape: %d", w.Code)
	}
}
