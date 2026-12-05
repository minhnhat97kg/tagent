//go:build audiocpp

// Package vieneu runs VieNeu-TTS v3 Turbo in process through the audio.cpp C API
// (github.com/0xShug0/audio.cpp, Apache-2.0; header and LICENSE.audiocpp copied
// from it). It needs no Python. Build with the audiocpp tag and libaudiocpp on
// the link path, see the tts-server target in the Makefile.
package vieneu

/*
#cgo CFLAGS: -I${SRCDIR}
#cgo LDFLAGS: -laudiocpp
#include <stdlib.h>
#include "audiocpp.h"
*/
import "C"

import (
	"encoding/binary"
	"fmt"
	"math"
	"sync"
	"unsafe"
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
	mu     sync.Mutex
	reg    *C.audiocpp_registry
	model  *C.audiocpp_model
	sess   *C.audiocpp_session
	g2p    *g2p
	def    Voice
	voices map[string]Voice
	southMarker string // toggle file for SouthRemap; see southMarkerOn
}

// Open loads the model and opens a TTS session.
func Open(c Config) (*Engine, error) {
	e := &Engine{def: Voice{c.ReferenceCodes, c.SpeakerEmbedding}, voices: c.Voices, southMarker: c.SouthMarker}
	if err := check(C.audiocpp_registry_create(nil, &e.reg), "registry"); err != nil {
		return nil, err
	}
	g, err := openG2P(c.G2PLibrary, c.G2PDict)
	if err != nil {
		e.Close()
		return nil, err
	}
	e.g2p = g
	model, family := cstr(c.Model), cstr("vieneu_v3_turbo")
	defer free(model, family)
	cfg := C.audiocpp_model_config{family_hint: family}
	if err := check(C.audiocpp_model_load(e.reg, model, &cfg, nil, &e.model), "load model"); err != nil {
		e.Close()
		return nil, err
	}

	// No G2P option: the session takes the phonemes that openG2P's sea-g2p made.
	opts := C.audiocpp_options_create()
	defer C.audiocpp_options_free(opts)

	backend := cstr("cpu")
	defer free(backend)
	bc := C.audiocpp_backend_config{backend: backend, device: 0, threads: C.int(max(c.Threads, 1))}
	task, mode := cstr("tts"), cstr("offline")
	defer free(task, mode)
	if err := check(C.audiocpp_session_create(e.model, task, mode, &bc, opts, &e.sess), "session"); err != nil {
		e.Close()
		return nil, err
	}
	return e, nil
}

// Synthesize returns the speech for text as mono float samples and their rate.
func (e *Engine) Synthesize(text string) ([]float32, int, error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	ph, err := phonemizeCues(text, e.g2p.phrase, e.g2p.puncNorm)
	if err != nil {
		return nil, 0, err
	}
	req := C.audiocpp_request_create()
	defer C.audiocpp_request_free(req)
	if southMarkerOn(e.southMarker) {
		ph = SouthRemap(ph)
	}
	t := cstr(ph)
	err = check(C.audiocpp_request_set_text(req, t, nil), "text")
	free(t)
	if err != nil {
		return nil, 0, err
	}
	v := pickVoice(text, e.voices, e.def)
	for key, val := range map[string]string{
		"reference_codes_file":   v.ReferenceCodes,
		"speaker_embedding_file": v.SpeakerEmbedding,
	} {
		k, v := cstr(key), cstr(val)
		err := check(C.audiocpp_request_set_option(req, k, v), "request option "+key)
		free(k, v)
		if err != nil {
			return nil, 0, err
		}
	}

	var res *C.audiocpp_result
	if err := check(C.audiocpp_session_run(e.sess, req, &res), "run"); err != nil {
		return nil, 0, err
	}
	defer C.audiocpp_result_free(res)
	var samples *C.float
	var frames C.size_t
	var rate, channels C.int
	if err := check(C.audiocpp_result_audio(res, &samples, &frames, &rate, &channels), "result"); err != nil {
		return nil, 0, err
	}
	ch := int(channels)
	src := unsafe.Slice(samples, int(frames)*ch)
	mono := make([]float32, int(frames))
	for i := range mono {
		var sum float32
		for c := 0; c < ch; c++ {
			sum += float32(src[i*ch+c])
		}
		mono[i] = sum / float32(ch)
	}
	return mono, int(rate), nil
}

// Close frees the session, model and registry, in that order.
func (e *Engine) Close() {
	if e.sess != nil {
		C.audiocpp_session_free(e.sess)
	}
	if e.model != nil {
		C.audiocpp_model_free(e.model)
	}
	if e.reg != nil {
		C.audiocpp_registry_free(e.reg)
	}
	if e.g2p != nil {
		e.g2p.close()
	}
	e.sess, e.model, e.reg = nil, nil, nil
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

func check(s C.audiocpp_status, what string) error {
	if s != C.AUDIOCPP_OK {
		return fmt.Errorf("%s: %s", what, C.GoString(C.audiocpp_last_error()))
	}
	return nil
}

func cstr(s string) *C.char { return C.CString(s) }

func free(p ...*C.char) {
	for _, c := range p {
		C.free(unsafe.Pointer(c))
	}
}
