//go:build audiocpp

package asr

import (
	"strings"

	"tagent/internal/audiocpp"
)

// Engine is a loaded Qwen3-ASR model. Not safe for concurrent use.
type Engine struct{ sess *audiocpp.Session }

// Open loads the model at path (a standalone GGUF or a checkpoint directory).
func Open(path string, threads int) (*Engine, error) {
	sess, err := audiocpp.Open("qwen3_asr", path, "asr", threads)
	if err != nil {
		return nil, err
	}
	return &Engine{sess}, nil
}

// Transcribe returns the words in the mono samples. An empty language detects it.
func (e *Engine) Transcribe(samples []float32, rate int, language string) (string, error) {
	req := audiocpp.Request{Samples: samples, Rate: rate}
	if language != "" {
		req.Options = map[string]string{"language": language}
	}
	res, err := e.sess.Run(req)
	return strings.TrimSpace(res.Text), err
}

// Close frees the model.
func (e *Engine) Close() { e.sess.Close() }
