package main

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// fakeSynth counts calls and closes; Synthesize never fails.
type fakeSynth struct {
	calls  atomic.Int32
	closed atomic.Int32
}

func (f *fakeSynth) Synthesize(string) ([]float32, int, error) {
	f.calls.Add(1)
	return []float32{0}, 8000, nil
}

func (f *fakeSynth) Close() { f.closed.Add(1) }

// opener hands out fakes and can fail the next n opens.
type opener struct {
	mu    sync.Mutex
	built []*fakeSynth
	fail  int
}

var errOpen = errors.New("open failed")

func (o *opener) open() (synth, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.fail > 0 {
		o.fail--
		return nil, errOpen
	}
	f := &fakeSynth{}
	o.built = append(o.built, f)
	return f, nil
}

func (o *opener) count() int {
	o.mu.Lock()
	defer o.mu.Unlock()
	return len(o.built)
}

// gen returns the current unload generation.
func (l *lazy) generation() uint64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.gen
}

func TestIdleUnloadReload(t *testing.T) {
	o := &opener{}
	l, err := newLazy(o.open, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if o.count() != 1 || l.timer == nil {
		t.Fatalf("startup: %d opens, timer %v", o.count(), l.timer)
	}

	for cycle := 1; cycle <= 2; cycle++ {
		eng := o.built[cycle-1]
		l.expire(l.generation())
		l.expire(l.generation()) // second expire of the same engine is a no-op
		if got := eng.closed.Load(); got != 1 {
			t.Fatalf("cycle %d: closed %d times, want 1", cycle, got)
		}
		if _, _, err := l.Synthesize("xin chào"); err != nil {
			t.Fatal(err)
		}
		if o.count() != cycle+1 || o.built[cycle].calls.Load() != 1 {
			t.Fatalf("cycle %d: %d opens after reload", cycle, o.count())
		}
	}

	// A timer that fired before the last synthesis is stale and must not unload.
	stale := l.generation()
	last := o.built[o.count()-1]
	if _, _, err := l.Synthesize("lại"); err != nil {
		t.Fatal(err)
	}
	l.expire(stale)
	if got := last.closed.Load(); got != 0 {
		t.Fatalf("stale generation closed the engine %d times", got)
	}
	l.Close()
	if got := last.closed.Load(); got != 1 {
		t.Fatalf("Close closed the engine %d times, want 1", got)
	}

	never, err := newLazy(o.open, 0)
	if err != nil {
		t.Fatal(err)
	}
	if never.timer != nil {
		t.Fatal("idle=0 armed a timer")
	}
	if _, _, err := never.Synthesize("không bao giờ"); err != nil {
		t.Fatal(err)
	}
	if never.timer != nil || never.eng == nil {
		t.Fatal("idle=0 unloaded the engine")
	}
	never.Close()
}

func TestIdleReopenFailure(t *testing.T) {
	o := &opener{}
	l, err := newLazy(o.open, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	l.expire(l.generation())

	o.mu.Lock()
	o.fail = 1
	o.mu.Unlock()
	if _, _, err := l.Synthesize("lỗi"); !errors.Is(err, errOpen) {
		t.Fatalf("got %v, want %v", err, errOpen)
	}
	if _, _, err := l.Synthesize("thử lại"); err != nil {
		t.Fatalf("retry: %v", err)
	}
	if o.count() != 2 {
		t.Fatalf("%d opens, want 2", o.count())
	}
}

// blockingSynth holds Synthesize until released so the test can make the idle timer win the race.
type blockingSynth struct {
	started chan struct{}
	release chan struct{}
	closed  atomic.Int32
}

func (f *blockingSynth) Synthesize(string) ([]float32, int, error) {
	close(f.started)
	<-f.release
	return []float32{0}, 8000, nil
}

func (f *blockingSynth) Close() { f.closed.Add(1) }

func TestIdleNeverClosesDuringSynthesis(t *testing.T) {
	f := &blockingSynth{started: make(chan struct{}), release: make(chan struct{})}
	l, err := newLazy(func() (synth, error) { return f, nil }, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()

	stale := l.generation()
	done := make(chan error)
	go func() {
		_, _, err := l.Synthesize("chậm")
		done <- err
	}()
	<-f.started

	expired := make(chan struct{})
	go func() {
		l.expire(stale) // blocks on the synthesis lock, then finds a stale generation
		close(expired)
	}()
	close(f.release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	<-expired
	if got := f.closed.Load(); got != 0 {
		t.Fatalf("engine closed %d times during synthesis", got)
	}
}
