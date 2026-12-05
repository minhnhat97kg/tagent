//go:build audiocpp

// Command tts-server serves the voice models on 127.0.0.1:8766. GET answers 204; POST takes text and
// answers a WAV (VieNeu-TTS, the contract of examples/panes/tts-server.py, which it replaces when
// built); POST /stt?language= takes a 16-bit PCM WAV and answers the transcript (Qwen3-ASR). Each
// model loads on first use and unloads when idle. Build with the audiocpp tag (see the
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

	"tagent/internal/asr"
	"tagent/internal/modelhost"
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
	idle := flag.Duration("idle", 5*time.Minute, "unload a model after this much idle time; the next request reloads it (0 = never)")
	asrModel := flag.String("asr-model", filepath.Join(dir, "qwen3-asr", "qwen3-asr-0.6b-q8_0.gguf"), "Qwen3-ASR model")
	flag.Parse()

	cfg := vieneu.Config{
		Model: *model, ReferenceCodes: *codes, SpeakerEmbedding: *emb,
		G2PLibrary: *g2pLib, G2PDict: *g2pDict, Threads: *threads, SouthMarker: *southMarker, Voices: voiceDirs(filepath.Join(dir, "vieneu")),
	}
	tts := modelhost.New("tts", *idle, func() (*vieneu.Engine, error) { return vieneu.Open(cfg) })
	defer tts.Close()
	// Load now so a broken TTS setup fails at startup, where the log is looked at.
	if err := tts.Do(func(*vieneu.Engine) error { return nil }); err != nil {
		log.Fatal(err)
	}
	stt := modelhost.New("asr", *idle, func() (*asr.Engine, error) { return asr.Open(*asrModel, *threads) })
	defer stt.Close()

	mux := http.NewServeMux()
	mux.Handle("/", ttsHandler(tts))
	mux.Handle("POST /stt", sttHandler(stt))
	log.Printf("tts-server listening on %s (idle unload after %v)", *addr, *idle)
	log.Fatal(http.ListenAndServe(*addr, mux))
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

func ttsHandler(tts *modelhost.Host[*vieneu.Engine]) http.Handler {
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
			var mono []float32
			var rate int
			err = tts.Do(func(e *vieneu.Engine) (err error) {
				mono, rate, err = e.Synthesize(string(body))
				return err
			})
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

func sttHandler(stt *modelhost.Host[*asr.Engine]) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 32<<20))
		if err != nil {
			http.Error(w, err.Error(), http.StatusRequestEntityTooLarge)
			return
		}
		samples, rate, err := asr.DecodeWAV(body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		var text string
		err = stt.Do(func(e *asr.Engine) (err error) {
			text, err = e.Transcribe(samples, rate, r.URL.Query().Get("language"))
			return err
		})
		if err != nil {
			log.Print(err)
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		io.WriteString(w, text)
	})
}
