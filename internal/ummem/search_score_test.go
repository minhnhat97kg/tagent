package ummem

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

func TestSearchMinScoreAbsolute(t *testing.T) {
	s := openStore(t, Options{})
	ctx := context.Background()
	capture(t, s, "p", "s1", "a", "quokka quokka quokka habitat", 1)
	capture(t, s, "p", "s2", "b", "a quokka seen once", 2)

	all, err := s.Search(ctx, Query{Text: "quokka"})
	if err != nil || len(all) != 2 || !(all[0].Score > all[1].Score) {
		t.Fatalf("baseline: %+v err=%v", all, err)
	}
	hits, err := s.Search(ctx, Query{Text: "quokka", MinScore: (all[0].Score + all[1].Score) / 2})
	if err != nil || len(hits) != 1 || hits[0].TraceIDs[0] != all[0].TraceIDs[0] {
		t.Fatalf("floor between the two scores: %+v err=%v", hits, err)
	}
	// An absolute floor can leave nothing: it does not depend on the best hit.
	hits, err = s.Search(ctx, Query{Text: "quokka", MinScore: all[0].Score + 1})
	if err != nil || len(hits) != 0 {
		t.Fatalf("floor above every score: %+v err=%v", hits, err)
	}
	hits, _ = s.Search(ctx, Query{Text: "quokka", MinScore: 0})
	if len(hits) != 2 {
		t.Fatalf("floor off: %d hits, want 2", len(hits))
	}
}

func TestSelectHitsPrefersTurnsWithinBudget(t *testing.T) {
	turn := func(id int64, n int, traces ...int64) Hit {
		return Hit{UnitID: id, Kind: "turn", Text: strings.Repeat("t", n), TraceIDs: traces}
	}
	window := func(id int64, n int, traces ...int64) Hit {
		return Hit{UnitID: id, Kind: "window", Text: strings.Repeat("w", n), TraceIDs: traces}
	}
	ids := func(hits []Hit) []int64 {
		var out []int64
		for _, h := range hits {
			out = append(out, h.UnitID)
		}
		return out
	}
	// Rank order: the best turn, a window over traces 1 and 2, then the turns of 1 and 2.
	cands := []Hit{turn(1, 10, 9), window(2, 8, 1, 2), turn(3, 10, 1), turn(4, 10, 2)}

	// Without a budget the window is kept (it outranks the turns), then dedupe applies.
	if got := ids(selectHits(cands, 3, 0)); fmt.Sprint(got) != "[1 2]" {
		t.Fatalf("no budget: %v, want [1 2]", got)
	}
	// Budget 25: the window fits, but the turns that fit are preferred. Output stays in rank order.
	if got := ids(selectHits(cands, 3, 25)); fmt.Sprint(got) != "[1 3]" {
		t.Fatalf("budget 25: %v, want turns [1 3]", got)
	}
	// Turns are full, so a window that fits in what is left is used.
	left := []Hit{turn(1, 10, 9), window(2, 4, 7, 8), turn(3, 10, 1)}
	if got := ids(selectHits(left, 3, 15)); fmt.Sprint(got) != "[1 2]" {
		t.Fatalf("window fills leftover: %v, want [1 2]", got)
	}
	// The best hit is returned even over budget.
	if got := ids(selectHits(cands, 3, 3)); fmt.Sprint(got) != "[1]" {
		t.Fatalf("tiny budget: %v, want [1]", got)
	}
}

// Substring queries must still reach text inside identifiers, both for
// code-like queries and for plain words the word index does not know.
func TestSearchSubstringStillFound(t *testing.T) {
	s := openStore(t, Options{})
	ctx := context.Background()
	id := capture(t, s, "p", "s1", "a", "the memGraph module reads fetch_user rows", 1)
	for i := 0; i < 30; i++ { // many word-index hits, so the word index is not thin
		capture(t, s, "p", fmt.Sprintf("x%d", i), fmt.Sprintf("n%d", i), "module reads rows today", i+2)
	}
	for _, q := range []string{"emGr", "mGraph", "ch_us", "emgrap"} {
		hits, err := s.Search(ctx, Query{Text: q, Limit: 3})
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, h := range hits {
			for _, tid := range h.TraceIDs {
				found = found || tid == id
			}
		}
		if !found {
			t.Fatalf("substring query %q: trace %d not found in %+v", q, id, hits)
		}
	}
}

func TestSearchExcludeSession(t *testing.T) {
	s := openStore(t, Options{})
	ctx := context.Background()
	own := capture(t, s, "p", "ticket-1", "a", "frobnicator reconfigure steps", 1)
	other := capture(t, s, "p", "ticket-2", "b", "frobnicator cache flush", 2)

	hits, err := s.Search(ctx, Query{Text: "frobnicator", ExcludeSession: "ticket-1"})
	if err != nil || len(hits) != 1 || !hitsCite(hits, other) || hitsCite(hits, own) {
		t.Fatalf("exclude ticket-1: hits=%+v err=%v", hits, err)
	}
	hits, _ = s.Search(ctx, Query{Text: "frobnicator", ExcludeSession: "ticket-1", Limit: 1})
	if len(hits) != 1 || !hitsCite(hits, other) {
		t.Fatalf("exclusion must apply before the cut: %+v", hits)
	}
	if hits, _ := s.Search(ctx, Query{Text: "frobnicator"}); len(hits) != 2 {
		t.Fatalf("no exclusion: %d hits, want 2", len(hits))
	}
}
