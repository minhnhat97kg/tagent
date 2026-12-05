package web

import (
	"bytes"
	"encoding/json"
	"net/http"
	"regexp"
	"strings"
)

var sttLanguage = regexp.MustCompile(`^[A-Za-z]{0,20}$`)

// stt is POST /api/stt {wav, language?}: runs the user's <config dir>/stt program (WAV on stdin,
// language as the argument, transcript on stdout). No program: 404.
func (s *server) stt(w http.ResponseWriter, r *http.Request) {
	var in struct {
		WAV      []byte // base64 in JSON
		Language string
	}
	// Larger than readBody's limit: 16 MB holds about six minutes of 16 kHz mono.
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<20)).Decode(&in); err != nil {
		fail(w, err)
		return
	}
	if len(in.WAV) == 0 || !sttLanguage.MatchString(in.Language) {
		http.Error(w, "need a wav, and language must be a plain name", http.StatusBadRequest)
		return
	}
	var args []string
	if in.Language != "" {
		args = []string{in.Language}
	}
	if out, ok := voiceProgram(w, r, "stt", bytes.NewReader(in.WAV), args...); ok {
		writeJSON(w, map[string]string{"text": strings.TrimSpace(string(out))})
	}
}
