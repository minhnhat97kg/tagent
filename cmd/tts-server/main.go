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
	"time"

	"tagent/internal/vieneu"
)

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
	southMarker := flag.String("south-marker", filepath.Join(dir, "vieneu", "south-remap.on"), "when this file exists, phonemes are remapped to Southern pronunciation (experiment)")
	idle := flag.Duration("idle", 5*time.Minute, "unload the model after this much idle time; the next request reloads it (0 = never)")
	flag.Parse()

	cfg := vieneu.Config{
		Model: *model, ReferenceCodes: *codes, SpeakerEmbedding: *emb,
		G2PLibrary: *g2pLib, G2PDict: *g2pDict, Threads: *threads, SouthMarker: *southMarker, Voices: voiceDirs(filepath.Join(dir, "vieneu")),
	}
	eng, err := newLazy(func() (synth, error) {
		eng, err := vieneu.Open(cfg)
		if err != nil {
			return nil, err // literal nil: a nil *vieneu.Engine in the interface would not test as nil
		}
		return eng, nil
	}, *idle)
	if err != nil {
		log.Fatal(err)
	}
	defer eng.Close()

	log.Printf("tts-server listening on %s (idle unload after %v)", *addr, *idle)
	log.Fatal(http.ListenAndServe(*addr, handler(eng)))
}

// voiceDirs finds root/voice-laugh, voice-sigh and voice-neutral: each holds reference_codes.txt and
// speaker.emb.txt, as voice/ does. A cue whose directory is incomplete has no voice of its own.
func voiceDirs(root string) map[string]vieneu.Voice {
	voices := map[string]vieneu.Voice{}
	for _, cue := range []string{"laugh", "sigh", "neutral"} {
		d := filepath.Join(root, "voice-"+cue)
		v := vieneu.Voice{ReferenceCodes: filepath.Join(d, "reference_codes.txt"), SpeakerEmbedding: filepath.Join(d, "speaker.emb.txt")}
		if _, err := os.Stat(v.ReferenceCodes); err != nil {
			continue
		}
		if _, err := os.Stat(v.SpeakerEmbedding); err != nil {
			continue
		}
		voices[cue] = v
		log.Printf("voice %s: %s", cue, d)
	}
	return voices
}

func handler(eng synth) http.Handler {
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
			mono, rate, err := eng.Synthesize(string(body))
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
