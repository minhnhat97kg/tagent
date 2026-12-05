package web

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSTT(t *testing.T) {
	s := &server{}
	post := func(body string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		s.stt(w, httptest.NewRequest("POST", "/api/stt", strings.NewReader(body)))
		return w
	}
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if w := post(`{"wav":"aGk="}`); w.Code != 404 {
		t.Fatal("no program:", w.Code, w.Body)
	}
	dir := filepath.Dir(uiDir())
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, "stt"), []byte("#!/bin/sh\necho \"$1:$(cat)\"\n"), 0o755)
	if w := post(`{"wav":"aGk=","language":"Vietnamese"}`); w.Body.String() != "{\"text\":\"Vietnamese:hi\"}\n" {
		t.Fatal(w.Code, w.Body)
	}
	for _, bad := range []string{`{}`, `{"wav":"aGk=","language":"a&b"}`} {
		if w := post(bad); w.Code != 400 {
			t.Fatal(bad, w.Code)
		}
	}
}
