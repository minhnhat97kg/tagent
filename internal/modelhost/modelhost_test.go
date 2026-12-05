package modelhost

import (
	"errors"
	"testing"
	"time"
)

type fake struct{ closed int }

func (f *fake) Close() { f.closed++ }

func TestHost(t *testing.T) {
	var built []*fake
	var openErr error
	h := New("fake", time.Hour, func() (*fake, error) {
		if openErr != nil {
			return nil, openErr
		}
		built = append(built, &fake{})
		return built[len(built)-1], nil
	})
	use := func() error { return h.Do(func(*fake) error { return nil }) }

	if len(built) != 0 {
		t.Fatal("New loaded the model")
	}
	openErr = errors.New("boom")
	if err := use(); !errors.Is(err, openErr) {
		t.Fatal("open error:", err)
	}
	openErr = nil
	if use() != nil || use() != nil || len(built) != 1 {
		t.Fatal("want one load, got", len(built))
	}
	stale := h.gen
	use()
	h.expire(stale) // a timer that fired before the last use must not unload
	if built[0].closed != 0 {
		t.Fatal("stale timer unloaded")
	}
	h.expire(h.gen)
	h.expire(h.gen)
	if built[0].closed != 1 {
		t.Fatal("closed", built[0].closed)
	}
	use()
	h.Close()
	if len(built) != 2 || built[1].closed != 1 {
		t.Fatal("reload/close")
	}
}

func TestHostTimerAndBusy(t *testing.T) {
	f := &fake{}
	h := New("fake", time.Millisecond, func() (*fake, error) { return f, nil })
	h.Do(func(*fake) error {
		time.Sleep(5 * time.Millisecond)
		if f.closed != 0 {
			t.Error("closed during use")
		}
		return nil
	})
	for i := 0; i < 1000; i++ {
		h.mu.Lock()
		loaded := h.loaded
		h.mu.Unlock()
		if !loaded {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("never unloaded")
}
