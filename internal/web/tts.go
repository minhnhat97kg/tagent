package web

import (
	"bytes"
	"context"
	"io"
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
	if out, ok := voiceProgram(w, r, "tts", strings.NewReader(in.Text)); ok {
		writeJSON(w, map[string][]byte{"wav": out}) // base64: the pane bridge carries JSON only
	}
}

// voiceProgram runs the user's <config dir>/name program on stdin and returns its stdout; it has
// already answered the request when it returns false.
func voiceProgram(w http.ResponseWriter, r *http.Request, name string, stdin io.Reader, args ...string) ([]byte, bool) {
	bin := filepath.Join(filepath.Dir(uiDir()), name)
	if _, err := os.Stat(bin); uiDir() == "" || err != nil {
		http.Error(w, "no "+name+" program in the config dir", http.StatusNotFound)
		return nil, false
	}
	ctx, cancel := context.WithTimeout(r.Context(), time.Minute)
	defer cancel()
	var out, errb bytes.Buffer
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = stdin, &out, &errb
	cmd.WaitDelay = time.Second // a killed wrapper's child may still hold the pipes
	if err := cmd.Run(); err != nil {
		http.Error(w, name+": "+err.Error()+": "+strings.TrimSpace(errb.String()), http.StatusInternalServerError)
		return nil, false
	}
	return out.Bytes(), true
}
