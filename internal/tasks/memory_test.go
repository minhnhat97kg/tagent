package tasks

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"tagent/internal/ummem"
)

func openMemoryStore(t *testing.T) *ummem.Store {
	t.Helper()
	st, err := ummem.Open(context.Background(), filepath.Join(t.TempDir(), "ummem.db"), ummem.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	// Test texts are short, so their bm25 scores sit below the production floor.
	prev := memoryMinScore
	memoryMinScore = 0
	t.Cleanup(func() { memoryMinScore = prev })
	return st
}

func TestTicketCaptureIdempotent(t *testing.T) {
	st := openMemoryStore(t)
	ctx := context.Background()
	tk := Task{ID: "7", Title: "frobnicator", Comments: []TaskComment{
		{ID: "c1", Author: "dev", Body: "frobnicator needs the cache flushed first"},
		{ID: "c2", Author: "system", Body: "routing note"},
	}}
	for i := 0; i < 2; i++ {
		if err := CaptureTicket(ctx, st, tk); err != nil {
			t.Fatalf("capture run %d: %v", i, err)
		}
	}
	hits, err := st.Search(ctx, ummem.Query{Text: "frobnicator"})
	if err != nil || len(hits) != 1 {
		t.Fatalf("after two captures: %d hits, err=%v; want 1 (no duplicate trace)", len(hits), err)
	}
	if strings.Contains(hits[0].Text, "routing note") {
		t.Fatalf("system notes must not be captured: %q", hits[0].Text)
	}
}

func TestRecallNoHitsSkipsBlock(t *testing.T) {
	st := openMemoryStore(t)
	ctx := context.Background()
	if err := CaptureTicket(ctx, st, Task{ID: "1", Title: "quokka habitat", Comments: []TaskComment{{ID: "c", Author: "dev", Body: "quokka habitat survey"}}}); err != nil {
		t.Fatal(err)
	}
	none := Task{ID: "2", Title: "payment webhook retries", Text: "stripe signature check"}
	hits, err := RecallHits(ctx, st, none, MemoryConfig{Inject: true})
	if err != nil {
		t.Fatal(err)
	}
	if block := FormatRecall(hits); block != "" {
		t.Fatalf("no qualifying hit must give no block, got %q", block)
	}
	empty := openMemoryStore(t)
	if hits, _ := RecallHits(ctx, empty, Task{ID: "3", Title: "quokka"}, MemoryConfig{}); FormatRecall(hits) != "" {
		t.Fatal("empty store must give no block")
	}
}

func TestRecallNeedsCitation(t *testing.T) {
	st := openMemoryStore(t)
	ctx := context.Background()
	if err := CaptureTicket(ctx, st, Task{ID: "1", Title: "quokka habitat", Comments: []TaskComment{{ID: "c", Author: "dev", Body: "quokka habitat survey"}}}); err != nil {
		t.Fatal(err)
	}
	uncited := Task{ID: "2", Title: "quokka habitat notes", Text: "quokka habitat survey results"}
	if hits, _ := RecallHits(ctx, st, uncited, MemoryConfig{}); hits != nil {
		t.Fatalf("a ticket without a #N citation must get no recall, got %+v", hits)
	}
	cited := Task{ID: "2", Title: "quokka habitat notes", Text: "see #1"}
	if hits, _ := RecallHits(ctx, st, cited, MemoryConfig{}); len(hits) != 1 {
		t.Fatalf("cited ticket 1 should be recalled, got %+v", hits)
	}
}

func TestRecallExcludesSameTicket(t *testing.T) {
	st := openMemoryStore(t)
	ctx := context.Background()
	self := Task{ID: "10", Title: "frobnicator reconfigure", Comments: []TaskComment{{ID: "c", Author: "dev", Body: "frobnicator reconfigure steps"}}}
	if err := CaptureTicket(ctx, st, self); err != nil {
		t.Fatal(err)
	}
	if hits, _ := RecallHits(ctx, st, self, MemoryConfig{}); len(hits) != 0 {
		t.Fatalf("a ticket must not recall its own traces: %+v", hits)
	}
	other := Task{ID: "11", Title: "frobnicator follow-up, see #10"}
	hits, err := RecallHits(ctx, st, other, MemoryConfig{})
	if err != nil || len(hits) != 1 || !strings.Contains(FormatRecall(hits), "Ticket 10:") {
		t.Fatalf("other ticket should recall ticket 10: hits=%+v err=%v", hits, err)
	}
	if !strings.HasPrefix(FormatRecall(hits), memoryHeader) {
		t.Fatal("block must carry the stale-context wrapper")
	}
}

func TestMemoryPromptOffIsEmpty(t *testing.T) {
	dir := t.TempDir()
	scopeRoots.Store("memtest-off", dir)
	defer scopeRoots.Delete("memtest-off")
	prev := memoryMinScore
	memoryMinScore = 0
	defer func() { memoryMinScore = prev }()
	captureItems("memtest-off", []memoryItem{traceOf(Task{ID: "1", Title: "frobnicator"}, "c", "dev", "frobnicator cache")})
	if _, err := os.Stat(filepath.Join(dir, ".tasks", "ummem.db")); err != nil {
		t.Fatalf("capture should write the store: %v", err)
	}
	if got := MemoryPrompt("memtest-off", Task{ID: "2", Title: "frobnicator"}, MemoryConfig{}); got != "" {
		t.Fatalf("inject off must be empty, got %q", got)
	}
	if got := MemoryPrompt("memtest-on", Task{ID: "2", Title: "frobnicator"}, MemoryConfig{Inject: true}); got != "" {
		t.Fatalf("unknown scope must be empty, got %q", got)
	}
	if got := MemoryPrompt("memtest-off", Task{ID: "2", Title: "frobnicator, see #1"}, MemoryConfig{Inject: true}); !strings.Contains(got, "Ticket 1:") {
		t.Fatalf("inject on should recall ticket 1, got %q", got)
	}
}

func TestCaptureFailureNeverFails(t *testing.T) {
	bad := t.TempDir()
	if err := os.WriteFile(filepath.Join(bad, ".tasks"), []byte("not a dir"), 0o644); err != nil {
		t.Fatal(err)
	}
	scopeRoots.Store("memtest-bad", bad)
	defer scopeRoots.Delete("memtest-bad")
	captureItems("memtest-bad", []memoryItem{traceOf(Task{ID: "1", Title: "x"}, "c", "dev", "body")})
	if got := MemoryPrompt("memtest-bad", Task{ID: "2", Title: "x"}, MemoryConfig{Inject: true}); got != "" {
		t.Fatalf("unavailable store must give no block, got %q", got)
	}
}

func TestMemoryConfigValidation(t *testing.T) {
	if _, err := ParseBoardConfig([]byte("memory:\n  inject: true\n  max_chars: 900\n  max_hits: 2\n")); err != nil {
		t.Fatalf("valid memory block rejected: %v", err)
	}
	if _, err := ParseBoardConfig([]byte("memory:\n  injct: true\n")); err == nil {
		t.Fatal("misspelled memory key must be rejected, not ignored")
	}
	if _, err := ParseBoardConfig([]byte("memory:\n  max_hits: -1\n")); err == nil {
		t.Fatal("negative max_hits must be rejected")
	}
	if _, err := ParseBoardConfig([]byte("memory:\n  max_chars: -5\n")); err == nil {
		t.Fatal("negative max_chars must be rejected")
	}
}
