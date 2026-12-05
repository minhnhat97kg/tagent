// Package modelhost loads models on demand and unloads each one after it has been idle.
package modelhost

import (
	"log"
	"sync"
	"time"
)

// Model is anything holding memory that Close frees.
type Model interface{ Close() }

// Host keeps one model open until it has been idle for idle, then frees it and reopens it on the
// next Do. One mutex covers use, unload and reload, so a model is never closed during a call and
// calls into it are serialized. The generation counter makes a timer that fired during a call a
// no-op when it finally gets the lock.
type Host[M Model] struct {
	mu     sync.Mutex
	name   string
	idle   time.Duration
	open   func() (M, error)
	m      M
	loaded bool
	timer  *time.Timer
	gen    uint64
}

// New returns a Host that loads nothing until the first Do. idle <= 0 never unloads.
func New[M Model](name string, idle time.Duration, open func() (M, error)) *Host[M] {
	return &Host[M]{name: name, idle: idle, open: open}
}

// Do runs fn with the model, loading it first if needed. A failed load is retried by the next Do;
// an error from fn keeps the model loaded.
func (h *Host[M]) Do(fn func(M) error) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.stop()
	if !h.loaded {
		start := time.Now()
		m, err := h.open()
		if err != nil {
			return err
		}
		h.m, h.loaded = m, true
		log.Printf("%s: loaded in %v", h.name, time.Since(start).Round(time.Millisecond))
	}
	defer h.arm()
	return fn(h.m)
}

// Close unloads the model.
func (h *Host[M]) Close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.stop()
	h.unload()
}

// expire unloads the model when the timer of generation gen is still current.
func (h *Host[M]) expire(gen uint64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if gen == h.gen && h.loaded {
		h.unload()
		log.Printf("%s: unloaded after %v idle", h.name, h.idle)
	}
}

// unload frees the model; caller holds h.mu.
func (h *Host[M]) unload() {
	if h.loaded {
		h.m.Close()
		var zero M
		h.m, h.loaded = zero, false
	}
}

// arm starts the unload timer; caller holds h.mu.
func (h *Host[M]) arm() {
	if h.idle <= 0 {
		return
	}
	gen := h.gen
	h.timer = time.AfterFunc(h.idle, func() { h.expire(gen) })
}

// stop invalidates any pending unload; caller holds h.mu.
func (h *Host[M]) stop() {
	h.gen++
	if h.timer != nil {
		h.timer.Stop()
		h.timer = nil
	}
}
