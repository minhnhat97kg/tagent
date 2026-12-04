package web

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTTS(t *testing.T) {
	s := &server{}
	post := func(body string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		s.tts(w, httptest.NewRequest("POST", "/api/tts", strings.NewReader(body)))
		return w
	}
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if w := post(`{"text":"hi"}`); w.Code != 404 {
		t.Fatal("no program:", w.Code, w.Body)
	}
	dir := filepath.Dir(uiDir())
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, "tts"), []byte("#!/bin/sh\ncat\n"), 0o755)
	if w := post(`{"text":"hi"}`); w.Body.String() != "{\"wav\":\"aGk=\"}\n" {
		t.Fatal(w.Code, w.Body)
	}
	if w := post(`{"text":" "}`); w.Code != 400 {
		t.Fatal("empty:", w.Code)
	}
}
