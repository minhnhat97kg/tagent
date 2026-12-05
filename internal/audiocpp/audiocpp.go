//go:build audiocpp

package audiocpp

/*
#cgo CFLAGS: -I${SRCDIR}
#cgo LDFLAGS: -laudiocpp
#include <stdlib.h>
#include "audiocpp.h"
*/
import "C"

import (
	"fmt"
	"unsafe"
)

// Session is one loaded model with a warm offline session on the CPU. Not safe for concurrent use.
type Session struct {
	reg   *C.audiocpp_registry
	model *C.audiocpp_model
	sess  *C.audiocpp_session
}

// Open loads the model at path as family and opens a session for task ("tts", "asr").
func Open(family, path, task string, threads int) (*Session, error) {
	s := &Session{}
	if err := check(C.audiocpp_registry_create(nil, &s.reg), "registry"); err != nil {
		return nil, err
	}
	cfamily, cpath, ctask, mode, backend := C.CString(family), C.CString(path), C.CString(task), C.CString("offline"), C.CString("cpu")
	defer free(cfamily, cpath, ctask, mode, backend)
	cfg := C.audiocpp_model_config{family_hint: cfamily}
	if err := check(C.audiocpp_model_load(s.reg, cpath, &cfg, nil, &s.model), "load model"); err != nil {
		s.Close()
		return nil, err
	}
	opts := C.audiocpp_options_create()
	defer C.audiocpp_options_free(opts)
	bc := C.audiocpp_backend_config{backend: backend, device: 0, threads: C.int(max(threads, 1))}
	if err := check(C.audiocpp_session_create(s.model, ctask, mode, &bc, opts, &s.sess), "session"); err != nil {
		s.Close()
		return nil, err
	}
	return s, nil
}

// Request is the input of one run; zero fields are not set.
type Request struct {
	Text    string
	Samples []float32 // mono PCM
	Rate    int
	Options map[string]string
}

// Result holds what the task produced.
type Result struct {
	Text  string
	Audio []float32 // mono; multi-channel output is averaged
	Rate  int
}

// Run executes one request.
func (s *Session) Run(in Request) (Result, error) {
	var out Result
	req := C.audiocpp_request_create()
	defer C.audiocpp_request_free(req)
	if in.Text != "" {
		t := C.CString(in.Text)
		defer free(t)
		if err := check(C.audiocpp_request_set_text(req, t, nil), "text"); err != nil {
			return out, err
		}
	}
	if len(in.Samples) > 0 {
		err := check(C.audiocpp_request_set_audio(req, (*C.float)(unsafe.Pointer(&in.Samples[0])),
			C.size_t(len(in.Samples)), C.int(in.Rate), 1), "audio")
		if err != nil {
			return out, err
		}
	}
	for key, val := range in.Options {
		k, v := C.CString(key), C.CString(val)
		err := check(C.audiocpp_request_set_option(req, k, v), "request option "+key)
		free(k, v)
		if err != nil {
			return out, err
		}
	}

	var res *C.audiocpp_result
	if err := check(C.audiocpp_session_run(s.sess, req, &res), "run"); err != nil {
		return out, err
	}
	defer C.audiocpp_result_free(res)

	var text, lang *C.char
	if C.audiocpp_result_text(res, &text, &lang) == C.AUDIOCPP_OK {
		out.Text = C.GoString(text)
	}
	var samples *C.float
	var frames C.size_t
	var rate, channels C.int
	if C.audiocpp_result_audio(res, &samples, &frames, &rate, &channels) == C.AUDIOCPP_OK {
		ch := int(channels)
		src := unsafe.Slice(samples, int(frames)*ch)
		out.Audio, out.Rate = make([]float32, int(frames)), int(rate)
		for i := range out.Audio {
			var sum float32
			for c := 0; c < ch; c++ {
				sum += float32(src[i*ch+c])
			}
			out.Audio[i] = sum / float32(ch)
		}
	}
	return out, nil
}

// Close frees the session, model and registry, in that order.
func (s *Session) Close() {
	if s.sess != nil {
		C.audiocpp_session_free(s.sess)
	}
	if s.model != nil {
		C.audiocpp_model_free(s.model)
	}
	if s.reg != nil {
		C.audiocpp_registry_free(s.reg)
	}
	s.sess, s.model, s.reg = nil, nil, nil
}

func check(s C.audiocpp_status, what string) error {
	if s != C.AUDIOCPP_OK {
		return fmt.Errorf("%s: %s", what, C.GoString(C.audiocpp_last_error()))
	}
	return nil
}

func free(p ...*C.char) {
	for _, c := range p {
		C.free(unsafe.Pointer(c))
	}
}
