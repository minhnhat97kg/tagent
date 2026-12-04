package web

import (
	"bytes"
	"context"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// tts is POST /api/tts {text}: runs the user's <config dir>/tts program (text on stdin, WAV on stdout), for
// panes on devices too weak to synthesize themselves. No program, no voice: 404.
func (s *server) tts(w http.ResponseWriter, r *http.Request) {
	var in struct{ Text string }
	if err := readBody(r, &in); err != nil {
		fail(w, err)
		return
	}
	if in.Text = strings.TrimSpace(in.Text); in.Text == "" || len(in.Text) > 2000 {
		http.Error(w, "text must be 1 to 2000 bytes", http.StatusBadRequest)
		return
	}
	bin := filepath.Join(filepath.Dir(uiDir()), "tts")
	if _, err := os.Stat(bin); uiDir() == "" || err != nil {
		http.Error(w, "no tts program in the config dir", http.StatusNotFound)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), time.Minute)
	defer cancel()
	var out, errb bytes.Buffer
	cmd := exec.CommandContext(ctx, bin)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = strings.NewReader(in.Text), &out, &errb
	cmd.WaitDelay = time.Second // a killed wrapper's child may still hold the pipes
	if err := cmd.Run(); err != nil {
		http.Error(w, "tts: "+err.Error()+": "+strings.TrimSpace(errb.String()), http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string][]byte{"wav": out.Bytes()}) // base64: the pane bridge carries JSON only
}
