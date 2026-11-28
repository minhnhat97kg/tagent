package ummem

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestCaptureIdempotent(t *testing.T) {
	s := openStore(t, Options{})
	id1 := capture(t, s, "p", "s", "ext-1", "first turn", 1)
	capture(t, s, "p", "s", "ext-2", "second turn", 2)
	var units int
	s.db.QueryRow(`SELECT count(*) FROM context_units`).Scan(&units)

	id2 := capture(t, s, "p", "s", "ext-1", "first turn", 3)
	if id2 != id1 {
		t.Fatalf("same content: id=%d, want %d", id2, id1)
	}
	if _, err := s.Capture(context.Background(), CaptureInput{
		ProjectID: "p", Source: "chat", ExternalID: "ext-1", SessionID: "s", Text: "first turn, edited",
	}); !errors.Is(err, ErrConflict) {
		t.Fatalf("different content: err=%v, want ErrConflict", err)
	}
	var traces, after int
	s.db.QueryRow(`SELECT count(*) FROM traces`).Scan(&traces)
	s.db.QueryRow(`SELECT count(*) FROM context_units`).Scan(&after)
	if traces != 2 || after != units {
		t.Fatalf("traces=%d units %d -> %d; want 2 and no new units", traces, units, after)
	}
}

func TestRedactAtCapture(t *testing.T) {
	s := openStore(t, Options{})
	id := capture(t, s, "p", "s", "", "deploy with password=hunter2 and key sk-abcdefghijklmnopqrstuvwx", 1)
	u, err := s.Get(context.Background(), 1)
	if err != nil {
		t.Fatal(err)
	}
	for _, leak := range []string{"hunter2", "sk-abcdefghijklmnopqrstuvwx"} {
		if strings.Contains(u.Text, leak) || strings.Contains(u.Traces[0].Text, leak) {
			t.Fatalf("secret %q stored in unit/trace text", leak)
		}
	}
	if !strings.Contains(u.Text, "[REDACTED:credential]") || !strings.Contains(u.Text, "[REDACTED:apikey]") {
		t.Fatalf("missing redaction markers: %q", u.Text)
	}
	if !u.Traces[0].Redacted || u.Traces[0].ID != id {
		t.Fatalf("trace not marked redacted: %+v", u.Traces[0])
	}
}

func TestNoSecretInFTS(t *testing.T) {
	s := openStore(t, Options{})
	capture(t, s, "p", "s", "", "token: abc123secretvalue and Bearer abcdefghijklmnop", 1)
	for _, leak := range []string{"abc123secretvalue", "abcdefghijklmnop"} {
		hits, err := s.Search(context.Background(), Query{Text: leak})
		if err != nil || len(hits) != 0 {
			t.Fatalf("search %q: hits=%d err=%v", leak, len(hits), err)
		}
	}
	var n int
	s.db.QueryRow(`SELECT count(*) FROM context_units WHERE search_text LIKE '%abc123secretvalue%'
		OR text LIKE '%abc123secretvalue%'`).Scan(&n)
	if n != 0 {
		t.Fatal("secret present in context_units")
	}
	s.db.QueryRow(`SELECT count(*) FROM fts_code WHERE fts_code MATCH '"abc123secretvalue"'`).Scan(&n)
	if n != 0 {
		t.Fatal("secret present in fts_code")
	}
}

func TestTombstoneHidden(t *testing.T) {
	s := openStore(t, Options{})
	ctx := context.Background()
	t1 := capture(t, s, "p", "s", "a", "alpha secret plan", 1)
	t2 := capture(t, s, "p", "s", "b", "beta visible", 2)

	if err := s.Tombstone(ctx, t1); err != nil {
		t.Fatal(err)
	}
	if err := s.Tombstone(ctx, t1); err != nil {
		t.Fatalf("second tombstone: %v", err)
	}
	if err := s.Tombstone(ctx, 999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown trace: err=%v, want ErrNotFound", err)
	}
	var text string
	s.db.QueryRow(`SELECT text FROM traces WHERE id = ?`, t1).Scan(&text)
	if text != "" {
		t.Fatalf("tombstoned text=%q, want empty", text)
	}
	if hits, _ := s.Search(ctx, Query{Text: "alpha"}); len(hits) != 0 {
		t.Fatalf("tombstoned text still searchable: %+v", hits)
	}
	hits, err := s.Search(ctx, Query{Text: "beta"})
	if err != nil || len(hits) != 1 || len(hits[0].TraceIDs) != 1 || hits[0].TraceIDs[0] != t2 {
		t.Fatalf("beta: hits=%+v err=%v", hits, err)
	}
	if _, err := s.Get(ctx, 1); !errors.Is(err, ErrNotFound) {
		t.Fatalf("turn unit of tombstoned trace: err=%v, want ErrNotFound", err)
	}
	// Re-capturing a tombstoned external id must not resurrect it.
	if _, err := s.Capture(ctx, CaptureInput{ProjectID: "p", Source: "chat", ExternalID: "a",
		SessionID: "s", Text: "alpha again"}); !errors.Is(err, ErrTombstoned) {
		t.Fatalf("recapture: err=%v, want ErrTombstoned", err)
	}
	if hits, _ := s.Search(ctx, Query{Text: "alpha"}); len(hits) != 0 {
		t.Fatal("tombstoned trace resurrected by recapture")
	}
}

func TestProjectScopeIsolation(t *testing.T) {
	s := openStore(t, Options{})
	ctx := context.Background()
	capture(t, s, "A", "s", "a", "shared keyword alpha", 1)
	capture(t, s, "B", "s", "b", "shared keyword alpha", 2)

	hits, _ := s.Search(ctx, Query{Text: "alpha", ProjectID: "A"})
	if len(hits) != 1 || hits[0].ProjectID != "A" {
		t.Fatalf("scope A: %+v", hits)
	}
	if hits, _ := s.Search(ctx, Query{Text: "alpha"}); len(hits) != 2 {
		t.Fatalf("no scope: %d hits, want 2", len(hits))
	}
	n, err := s.TombstoneProject(ctx, "A")
	if err != nil || n != 1 {
		t.Fatalf("TombstoneProject: n=%d err=%v", n, err)
	}
	if hits, _ := s.Search(ctx, Query{Text: "alpha", ProjectID: "A"}); len(hits) != 0 {
		t.Fatal("project A still searchable after TombstoneProject")
	}
	if hits, _ := s.Search(ctx, Query{Text: "alpha", ProjectID: "B"}); len(hits) != 1 {
		t.Fatal("project B affected by TombstoneProject(A)")
	}
}

func TestSameTextScopedByProjectAndSession(t *testing.T) {
	s := openStore(t, Options{})
	ctx := context.Background()
	a := capture(t, s, "A", "s1", "", "identical message", 1)
	b := capture(t, s, "B", "s1", "", "identical message", 2)
	c := capture(t, s, "A", "s2", "", "identical message", 3)
	if a == b || a == c || b == c {
		t.Fatalf("ids collide across scopes: %d %d %d", a, b, c)
	}
	hits, _ := s.Search(ctx, Query{Text: "identical", ProjectID: "B"})
	if len(hits) != 1 {
		t.Fatalf("project B: %d hits, want 1", len(hits))
	}
}

func TestExternalIDRedacted(t *testing.T) {
	s := openStore(t, Options{})
	capture(t, s, "p", "s", "key=sk-abcdefghijklmnopqrstuvwx", "some text", 1)
	var ext string
	s.db.QueryRow(`SELECT external_id FROM traces`).Scan(&ext)
	if strings.Contains(ext, "sk-abcdefghij") || !strings.Contains(ext, "[REDACTED:") {
		t.Fatalf("external id not redacted: %q", ext)
	}
}
