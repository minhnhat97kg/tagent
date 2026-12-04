//go:build audiocpp

// Command tts-server serves VieNeu-TTS on 127.0.0.1:8766 with the contract of
// examples/panes/tts-server.py, which it replaces when built: GET answers 204,
// POST takes the text and answers a WAV. Build with the audiocpp tag (see the
// tts-server target in the Makefile).
package main

import (
	"flag"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"tagent/internal/vieneu"
)

// The cue tags are dropped, not mapped: audio.cpp's vieneu_v3_turbo advertises no
// emotion or style conditioning, so bracket cues like "[cười]" would be spoken aloud.
var cues = strings.NewReplacer("<laugh>", "", "<sigh>", "", "<breath>", "")

func main() {
	home, _ := os.UserHomeDir()
	dir := filepath.Join(home, ".config", "tagent")
	addr := flag.String("addr", "127.0.0.1:8766", "listen address")
	model := flag.String("model", filepath.Join(dir, "vieneu", "vieneu-v3-turbo-q8_0.gguf"), "GGUF model")
	codes := flag.String("ref-codes", filepath.Join(dir, "vieneu", "voice", "reference_codes.txt"), "voice reference codes")
	emb := flag.String("speaker-emb", filepath.Join(dir, "vieneu", "voice", "speaker.emb.txt"), "voice speaker embedding")
	g2pLib := flag.String("g2p-lib", filepath.Join(dir, "vieneu", "libsea_g2p_rs.dylib"), "sea-g2p shared library")
	g2pDict := flag.String("g2p-dict", filepath.Join(dir, "vieneu", "sea_g2p.bin"), "sea-g2p dictionary")
	threads := flag.Int("threads", 4, "ggml threads")
	flag.Parse()

	eng, err := vieneu.Open(vieneu.Config{
		Model: *model, ReferenceCodes: *codes, SpeakerEmbedding: *emb,
		G2PLibrary: *g2pLib, G2PDict: *g2pDict, Threads: *threads,
	})
	if err != nil {
		log.Fatal(err)
	}
	defer eng.Close()

	log.Printf("tts-server listening on %s", *addr)
	log.Fatal(http.ListenAndServe(*addr, handler(eng)))
}

func handler(eng *vieneu.Engine) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet: // health check
			w.WriteHeader(http.StatusNoContent)
		case http.MethodPost:
			body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			mono, rate, err := eng.Synthesize(cues.Replace(string(body)))
			if err != nil {
				log.Print(err)
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			wav := vieneu.WAV(mono, rate)
			w.Header().Set("Content-Type", "audio/wav")
			w.Header().Set("Content-Length", strconv.Itoa(len(wav)))
			w.Write(wav)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	})
}
