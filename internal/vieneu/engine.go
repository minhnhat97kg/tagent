//go:build audiocpp

// Package vieneu runs VieNeu-TTS v3 Turbo in process on internal/audiocpp. It needs no Python.
package vieneu

/*
#include <stdlib.h>
*/
import "C"

import (
	"encoding/binary"
	"fmt"
	"math"
	"sync"
	"unsafe"

	"tagent/internal/audiocpp"
)

// Config names the files the engine loads. The text is phonemized here by sea-g2p, so the G2P
// fields are required.
type Config struct {
	Model            string           // vieneu-v3-turbo-q8_0.gguf
	ReferenceCodes   string           // the default voice's reference_codes_file
	SpeakerEmbedding string           // the default voice's speaker_embedding_file
	Voices           map[string]Voice // by cue name ("laugh", "sigh", "neutral"); see pickVoice
	G2PLibrary       string           // libsea_g2p_rs (sea-g2p C ABI)
	G2PDict          string           // sea_g2p.bin
	Threads          int
	SouthMarker      string // toggle file: when it exists, phonemes go through SouthRemap
}

// Engine keeps one warm session. Calls are serialized because the model is not
// thread safe.
type Engine struct {
	mu          sync.Mutex
	sess        *audiocpp.Session
	g2p         *g2p
	def         Voice
	voices      map[string]Voice
	southMarker string // toggle file for SouthRemap; see southMarkerOn
}

// Open loads the model and opens a TTS session.
func Open(c Config) (*Engine, error) {
	g, err := openG2P(c.G2PLibrary, c.G2PDict)
	if err != nil {
		return nil, err
	}
	// No G2P option: the session takes the phonemes that openG2P's sea-g2p made.
	sess, err := audiocpp.Open("vieneu_v3_turbo", c.Model, "tts", c.Threads)
	if err != nil {
		g.close()
		return nil, err
	}
	return &Engine{sess: sess, g2p: g, def: Voice{c.ReferenceCodes, c.SpeakerEmbedding}, voices: c.Voices, southMarker: c.SouthMarker}, nil
}

// Synthesize returns the speech for text as mono float samples and their rate.
func (e *Engine) Synthesize(text string) ([]float32, int, error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	ph, err := phonemizeCues(text, e.g2p.phrase, e.g2p.puncNorm)
	if err != nil {
		return nil, 0, err
	}
	if southMarkerOn(e.southMarker) {
		ph = SouthRemap(ph)
	}
	v := pickVoice(text, e.voices, e.def)
	res, err := e.sess.Run(audiocpp.Request{Text: ph, Options: map[string]string{
		"reference_codes_file":   v.ReferenceCodes,
		"speaker_embedding_file": v.SpeakerEmbedding,
	}})
	if err != nil {
		return nil, 0, err
	}
	if res.Audio == nil {
		return nil, 0, fmt.Errorf("result: no audio")
	}
	return res.Audio, res.Rate, nil
}

// Close frees the session and the G2P.
func (e *Engine) Close() {
	e.sess.Close()
	e.g2p.close()
}

// WAV encodes mono float samples as a 16-bit PCM WAV file.
func WAV(mono []float32, rate int) []byte {
	data := make([]byte, 2*len(mono))
	for i, s := range mono {
		v := math.Round(math.Max(-1, math.Min(1, float64(s))) * 32767)
		binary.LittleEndian.PutUint16(data[2*i:], uint16(int16(v)))
	}
	h := make([]byte, 44)
	copy(h[0:], "RIFF")
	binary.LittleEndian.PutUint32(h[4:], uint32(36+len(data)))
	copy(h[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(h[16:], 16)
	binary.LittleEndian.PutUint16(h[20:], 1) // PCM
	binary.LittleEndian.PutUint16(h[22:], 1) // mono
	binary.LittleEndian.PutUint32(h[24:], uint32(rate))
	binary.LittleEndian.PutUint32(h[28:], uint32(rate*2))
	binary.LittleEndian.PutUint16(h[32:], 2)
	binary.LittleEndian.PutUint16(h[34:], 16)
	copy(h[36:], "data")
	binary.LittleEndian.PutUint32(h[40:], uint32(len(data)))
	return append(h, data...)
}

func cstr(s string) *C.char { return C.CString(s) }

func free(p ...*C.char) {
	for _, c := range p {
		C.free(unsafe.Pointer(c))
	}
}
