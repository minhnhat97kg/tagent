//go:build audiocpp

package vieneu

import (
	"os"
	"strings"
	"testing"
)

// Runs only with the model files set: VIENEU_MODEL, VIENEU_REF_CODES,
// VIENEU_SPEAKER_EMB, and optionally VIENEU_G2P_LIB and VIENEU_G2P_DICT.
func TestSynthesize(t *testing.T) {
	model := os.Getenv("VIENEU_MODEL")
	if model == "" {
		t.Skip("VIENEU_MODEL not set")
	}
	eng, err := Open(Config{
		Model:            model,
		ReferenceCodes:   os.Getenv("VIENEU_REF_CODES"),
		SpeakerEmbedding: os.Getenv("VIENEU_SPEAKER_EMB"),
		G2PLibrary:       os.Getenv("VIENEU_G2P_LIB"),
		G2PDict:          os.Getenv("VIENEU_G2P_DICT"),
		Threads:          4,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer eng.Close()
	if ph, err := phonemizeCues("Nghe hay quá <laugh>.", eng.g2p.phrase, eng.g2p.puncNorm); err != nil || !strings.Contains(ph, "<|emotion_1|>") {
		t.Fatalf("cue phonemes %q, %v", ph, err)
	}
	mono, rate, err := eng.Synthesize("Xin chào các bạn.")
	if err != nil {
		t.Fatal(err)
	}
	if rate != 48000 || len(mono) < rate/2 {
		t.Fatalf("got rate %d and %d samples", rate, len(mono))
	}
	if w := WAV(mono, rate); string(w[:4]) != "RIFF" || len(w) != 44+2*len(mono) {
		t.Fatal("bad WAV")
	}
}
