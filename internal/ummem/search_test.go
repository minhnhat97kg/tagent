package ummem

import (
	"context"
	"testing"
	"time"
)

func TestSearchSanitise(t *testing.T) {
	s := openStore(t, Options{})
	capture(t, s, "p", "s", "", "plain words here", 1)
	ctx := context.Background()
	for _, q := range []string{`"`, `*`, `:`, `NEAR(a b)`, `a AND OR NOT`, `"unterminated`, `_ - ( )`, `x*:"^`, ``, `   `} {
		if _, err := s.Search(ctx, Query{Text: q}); err != nil {
			t.Fatalf("query %q: %v", q, err)
		}
	}
	if hits, err := s.Search(ctx, Query{Text: ""}); err != nil || hits != nil {
		t.Fatalf("empty query: hits=%v err=%v, want none", hits, err)
	}
}

func TestSearchIdentifierAndDiacritics(t *testing.T) {
	s := openStore(t, Options{})
	ctx := context.Background()
	capture(t, s, "p", "s", "a", "the memGraph module", 1)
	capture(t, s, "p", "s", "b", "call fetch_user first", 2)
	capture(t, s, "p", "s", "c", "Việt Nam travel notes", 3)

	for _, c := range []struct{ q string }{
		{"memGraph"}, {"mem graph"}, {"fetch_user"}, {"fetch user"},
		{"viet nam"}, {"Việt Nam"}, {"Viet Nam"},
	} {
		hits, err := s.Search(ctx, Query{Text: c.q})
		if err != nil || len(hits) == 0 {
			t.Fatalf("query %q: hits=%d err=%v", c.q, len(hits), err)
		}
	}
}

func TestSearchDedupeByTrace(t *testing.T) {
	s := openStore(t, Options{WindowTurns: 3})
	ctx := context.Background()
	capture(t, s, "p", "s", "t1", "alpha beta", 1)
	capture(t, s, "p", "s", "t2", "alpha gamma", 2)
	capture(t, s, "p", "s", "t3", "delta", 3)

	for _, q := range []string{"alpha", "delta", "alpha delta"} {
		hits, err := s.Search(ctx, Query{Text: q})
		if err != nil {
			t.Fatal(err)
		}
		seen := map[int64]bool{}
		for _, h := range hits {
			for _, tid := range h.TraceIDs {
				if seen[tid] {
					t.Fatalf("query %q: trace %d returned twice: %+v", q, tid, hits)
				}
				seen[tid] = true
			}
		}
		if len(hits) == 0 {
			t.Fatalf("query %q: no hits", q)
		}
	}
}

func TestGetReturnsEvidence(t *testing.T) {
	s := openStore(t, Options{WindowTurns: 3})
	ctx := context.Background()
	capture(t, s, "p", "s", "t1", "one", 1)
	capture(t, s, "p", "s", "t2", "two", 2)
	capture(t, s, "p", "s", "t3", "three", 3)
	// Units: turn1..turn3, window(t1,t2), window(t1..t3). Window(t1..t3) has id 5.
	var id int64
	s.db.QueryRow(`SELECT id FROM context_units WHERE kind = 'window' ORDER BY id DESC LIMIT 1`).Scan(&id)
	u, err := s.Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if u.Kind != "window" || len(u.Traces) != 3 || u.Traces[0].Text != "one" || u.Traces[2].Text != "three" {
		t.Fatalf("window evidence: %+v", u)
	}
	if !u.TEnd.Equal(base.Add(3 * time.Second)) {
		t.Fatalf("TEnd=%v", u.TEnd)
	}
}

func TestSearchTimeFilter(t *testing.T) {
	s := openStore(t, Options{})
	ctx := context.Background()
	capture(t, s, "p", "s", "old", "release notes", 0)
	capture(t, s, "p", "s", "new", "release notes", 100)
	hits, err := s.Search(ctx, Query{Text: "release", Since: base.Add(50 * time.Second)})
	if err != nil || len(hits) != 1 {
		t.Fatalf("since filter: hits=%d err=%v", len(hits), err)
	}
	hits, _ = s.Search(ctx, Query{Text: "release", Until: base.Add(50 * time.Second)})
	if len(hits) != 1 || hits[0].TraceIDs[0] != 1 {
		t.Fatalf("until filter: %+v", hits)
	}
}
