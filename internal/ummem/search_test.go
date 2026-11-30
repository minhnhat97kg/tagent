package ummem

import (
	"context"
	"fmt"
	"strings"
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

// Other projects fill the global top-N candidates; the scoped query must still
// find the one weak match in its own project.
func TestSearchScopeAppliedBeforeCandidateCut(t *testing.T) {
	s := openStore(t, Options{})
	ctx := context.Background()
	for i := 0; i < 200; i++ {
		capture(t, s, "A", "s", fmt.Sprintf("a%d", i), "deploy retry deploy retry", i+1)
	}
	b := capture(t, s, "B", "s", "b", "a long note that mentions deploy and retry among many other unrelated words", 300)

	hits, err := s.Search(ctx, Query{Text: "deploy retry", ProjectID: "B"})
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 1 || len(hits[0].TraceIDs) != 1 || hits[0].TraceIDs[0] != b {
		t.Fatalf("scope B: hits=%+v, want the one B unit", hits)
	}
}

// Units outside the time window must not use up the candidate cut. The
// in-range trace sits in its own session so no window spans the old traces.
func TestSearchTimeFilterAppliedBeforeCandidateCut(t *testing.T) {
	s := openStore(t, Options{})
	ctx := context.Background()
	for i := 0; i < 200; i++ {
		capture(t, s, "p", "s", fmt.Sprintf("o%d", i), "deploy retry deploy retry", i+1)
	}
	in := capture(t, s, "p", "s2", "in", "a long note that mentions deploy and retry among many other unrelated words", 1000)

	hits, err := s.Search(ctx, Query{Text: "deploy retry", Since: base.Add(500 * time.Second)})
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 1 || hits[0].TraceIDs[0] != in {
		t.Fatalf("since: hits=%+v, want only trace %d", hits, in)
	}
	hits, err = s.Search(ctx, Query{Text: "deploy retry", Until: base.Add(500 * time.Second)})
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 10 {
		t.Fatalf("until: %d hits, want the default limit of 10", len(hits))
	}
	for _, h := range hits {
		if h.TraceIDs[0] == in {
			t.Fatal("until filter returned a unit after the bound")
		}
	}
}

func TestSearchMinScoreRatio(t *testing.T) {
	s := openStore(t, Options{})
	ctx := context.Background()
	capture(t, s, "p", "s", "strong", "quokka quokka quokka habitat", 1)
	for i := 0; i < 20; i++ {
		capture(t, s, "p", "s", fmt.Sprintf("w%d", i), fmt.Sprintf("how the day went number %d with the usual stuff", i), 10+i)
	}
	// "day" is a content word the weak traces share ("how" and "the" are stopwords).
	q := Query{Text: "day quokka", Limit: 50}
	all, err := s.Search(ctx, q)
	if err != nil || len(all) < 5 {
		t.Fatalf("baseline: hits=%d err=%v", len(all), err)
	}
	q.MinScoreRatio = 0.5
	strict, err := s.Search(ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	if len(strict) != 1 || strict[0].TraceIDs[0] != 1 {
		t.Fatalf("ratio 0.5: %d hits, want only the quokka trace: %+v", len(strict), strict)
	}
	for _, h := range strict {
		if h.Score < 0.5*strict[0].Score {
			t.Fatalf("hit below ratio: %+v", h)
		}
	}
}

func TestSearchMaxCharsBudget(t *testing.T) {
	s := openStore(t, Options{})
	ctx := context.Background()
	// One session per trace, so no window units exist and only turns compete.
	capture(t, s, "p", "s1", "a", "kiwi", 1)
	big := "kiwi " + strings.Repeat("filler ", 40)
	capture(t, s, "p", "s2", "b", big, 2)
	capture(t, s, "p", "s3", "c", "kiwi x", 3)

	// Off by default: every hit comes back.
	if hits, _ := s.Search(ctx, Query{Text: "kiwi"}); len(hits) != 3 {
		t.Fatalf("no budget: %d hits, want 3", len(hits))
	}

	// The big hit does not fit in the budget and is skipped; the short ones fit.
	hits, err := s.Search(ctx, Query{Text: "kiwi", MaxChars: len("kiwi") + len("kiwi x")})
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 2 {
		t.Fatalf("budget: %d hits, want 2: %+v", len(hits), hits)
	}
	for _, h := range hits {
		if h.Text == big {
			t.Fatal("over-budget hit returned")
		}
	}

	// The best hit is always kept, even when it alone exceeds the budget.
	hits, err = s.Search(ctx, Query{Text: "kiwi", MaxChars: 3})
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 1 {
		t.Fatalf("tiny budget: %d hits, want the first hit only", len(hits))
	}
}
