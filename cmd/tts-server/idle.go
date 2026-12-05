package main

import (
	"log"
	"sync"
	"time"
)

// synth is the engine the server serves from: *vieneu.Engine in the build, a fake in tests.
type synth interface {
	Synthesize(string) ([]float32, int, error)
	Close()
}

// lazy keeps one synthesizer open until it has been idle for l.idle, then frees it and reopens
// it on the next Synthesize. One mutex covers synthesis, unloading and reloading, so the engine
// is never closed during a call. The generation counter makes a timer that fired while a
// synthesis was running a no-op when it finally gets the lock.
type lazy struct {
	mu    sync.Mutex
	open  func() (synth, error)
	idle  time.Duration
	eng   synth // nil while unloaded
	timer *time.Timer
	gen   uint64
}

// newLazy opens the engine eagerly and arms the unload timer.
func newLazy(open func() (synth, error), idle time.Duration) (*lazy, error) {
	l := &lazy{open: open, idle: idle}
	eng, err := open()
	if err != nil {
		return nil, err
	}
	l.eng = eng
	l.arm()
	return l, nil
}

// Synthesize uses the loaded engine, reopening it first if idle unloaded it, then re-arms the
// timer. An error from the engine keeps it loaded.
func (l *lazy) Synthesize(text string) ([]float32, int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.stop()
	if l.eng == nil {
		start := time.Now()
		eng, err := l.open()
		if err != nil {
			return nil, 0, err
		}
		l.eng = eng
		log.Printf("tts-server: engine reloaded in %v", time.Since(start).Round(time.Millisecond))
	}
	mono, rate, err := l.eng.Synthesize(text)
	l.arm()
	return mono, rate, err
}

// expire unloads the engine when the timer of generation gen is still current. A stale gen
// means a synthesis has run since that timer was armed: do nothing.
func (l *lazy) expire(gen uint64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if gen != l.gen || l.eng == nil {
		return
	}
	l.eng.Close()
	l.eng = nil
	l.timer = nil
	log.Printf("tts-server: engine unloaded after %v idle", l.idle)
}

// Close unloads the engine at shutdown.
func (l *lazy) Close() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.stop()
	if l.eng != nil {
		l.eng.Close()
		l.eng = nil
	}
}

// arm restarts the unload timer; caller holds l.mu.
func (l *lazy) arm() {
	l.stop()
	if l.idle <= 0 {
		return
	}
	gen := l.gen
	l.timer = time.AfterFunc(l.idle, func() { l.expire(gen) })
}

// stop invalidates any pending unload; caller holds l.mu.
func (l *lazy) stop() {
	l.gen++
	if l.timer != nil {
		l.timer.Stop()
		l.timer = nil
	}
}
