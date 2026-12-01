package board

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"tagent/internal/tasks"
	"tagent/internal/ummem"
)

// TestMemoryReplay replays every closed ticket of one task store offline. Each
// ticket's fresh-dispatch prompt is built without recall and with recall from
// all other tickets, then compared by chars/4 token estimate. It is skipped
// unless TAGENT_UMMEM_REPLAY names a scope's tasks directory:
//
//	TAGENT_UMMEM_REPLAY=<state>/context/<scope>/tasks go test ./internal/board -run TestMemoryReplay -v
//
// "Needed fact" is a proxy: the ticket mentions another ticket by id, and the
// recall block carries that ticket's trace. It does not judge answer quality.
func TestMemoryReplay(t *testing.T) {
	dir := os.Getenv("TAGENT_UMMEM_REPLAY")
	if dir == "" {
		t.Skip("set TAGENT_UMMEM_REPLAY to a scope's tasks directory")
	}
	files, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no ticket JSON in %q: %v", dir, err)
	}
	byID := map[string]tasks.Task{}
	var all []tasks.Task
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		var tk tasks.Task
		if err := json.Unmarshal(b, &tk); err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		byID[tk.ID] = tk
		all = append(all, tk)
	}

	ctx := context.Background()
	st, err := ummem.Open(ctx, filepath.Join(t.TempDir(), "replay.db"), ummem.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	for _, tk := range all {
		if err := tasks.CaptureTicket(ctx, st, tk); err != nil {
			t.Fatalf("capture %s: %v", tk.ID, err)
		}
	}

	cfg := tasks.MemoryConfig{Inject: true}
	status := tasks.Status{ID: "build", Job: "build"}
	next := []string{"testing", "blocked"}
	var n, withBlock, withRef, refHit, refInBase int
	var baseSum, injSum, deltaSum, deltaBlockSum float64
	var deltaUnrelSum float64
	var unrelN, unrelBlock, grew int
	for _, tk := range all {
		if (tk.Status != "done" && tk.Status != "closed") || len(tk.Comments) == 0 {
			continue
		}
		ev := tasks.Event{CommentID: tk.Comments[len(tk.Comments)-1].ID}
		base := statusPrompt(tk, status, ev, next, -1)
		hits, err := tasks.RecallHits(ctx, st, tk, cfg)
		if err != nil {
			t.Fatalf("recall %s: %v", tk.ID, err)
		}
		memo := tasks.FormatRecall(hits)
		inj := base
		if memo != "" {
			inj += "\n" + memo
		}
		bc, ic := chars4(base), chars4(inj)
		n++
		baseSum += bc
		injSum += ic
		deltaSum += ic - bc
		if memo != "" {
			withBlock++
			deltaBlockSum += ic - bc
		}
		if ic > bc {
			grew++
		}

		refs := refsOf(tk, byID)
		if len(refs) == 0 {
			unrelN++
			deltaUnrelSum += ic - bc
			if memo != "" {
				unrelBlock++
			}
		} else {
			withRef++
			found := false
			for _, r := range refs {
				if strings.Contains(base, "Ticket "+r+":") {
					refInBase++
				}
				if strings.Contains(memo, "Ticket "+r+":") {
					found = true
				}
			}
			if found {
				refHit++
			}
		}
		top := 0.0
		if len(hits) > 0 {
			top = hits[0].Score
		}
		t.Logf("ticket %s base=%d inj=%d delta=%+d hits=%d top=%.2f refs=%v", tk.ID, int(bc), int(ic), int(ic-bc), len(hits), top, refs)
	}
	if n == 0 {
		t.Fatal("no closed tickets with comments in the store")
	}
	pct := func(a, b int) float64 { return 100 * float64(a) / float64(max(b, 1)) }
	t.Logf("REPLAY tickets=%d (closed, with comments)", n)
	t.Logf("REPLAY mean chars/4: baseline=%.1f injected=%.1f delta=%+.1f (%+.1f%%)", baseSum/float64(n), injSum/float64(n), deltaSum/float64(n), 100*deltaSum/baseSum)
	t.Logf("REPLAY block present: %d/%d (%.1f%%); mean delta where block present=%+.1f", withBlock, n, pct(withBlock, n), deltaBlockSum/float64(max(withBlock, 1)))
	t.Logf("REPLAY prompts that grew: %d/%d", grew, n)
	t.Logf("REPLAY unrelated (no ticket ref): n=%d mean delta=%+.1f block present=%d", unrelN, deltaUnrelSum/float64(max(unrelN, 1)), unrelBlock)
	t.Logf("REPLAY needed fact (ref'd ticket in block): %d/%d tickets with refs; refs already in baseline prompt=%d", refHit, withRef, refInBase)
}

// refsOf lists the other tickets the brief (title and text) cites as "#N", that exist in the store.
// Only these can trigger recall, so only these count as needed facts.
func refsOf(tk tasks.Task, byID map[string]tasks.Task) []string {
	var out []string
	for _, id := range tasks.CitedTickets(tk.Title + "\n" + tk.Text) {
		if _, ok := byID[id]; ok && id != tk.ID {
			out = append(out, id)
		}
	}
	return out
}

// chars4 estimates tokens as runes/4.
func chars4(s string) float64 { return float64(utf8.RuneCountInString(s)) / 4 }
