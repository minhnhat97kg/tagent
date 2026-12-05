package board

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"tagent/internal/metrics"
	"tagent/internal/sharedctx"
	"tagent/internal/tasks"
)

// writeRuns records runs in the metrics state the way pane linking does.
func writeRuns(t *testing.T, scope string, runs ...metrics.Run) {
	t.Helper()
	p := filepath.Join(sharedctx.Dir(scope), "metrics", "state.json")
	if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(metrics.State{Runs: runs})
	if err := os.WriteFile(p, b, 0600); err != nil {
		t.Fatal(err)
	}
}

func tokenRun(task, role string, tokens int64) metrics.Run {
	return metrics.Run{TaskID: task, Agent: role, Started: time.Now(), EndTotal: tokens, HasStart: true, HasEnd: true}
}

const tokenCapBoard = `max_fires_per_hour: 10
max_tokens_per_role: 1000
triggers:
  - on: comment
    agent: planner
`

// A role past its token cap on a ticket blocks the ticket and is not dispatched again.
func TestTokenCapBlocksTicket(t *testing.T) {
	dir, scope := setup(t, tokenCapBoard)
	task, _ := tasks.Add(scope, "request", nil)
	writeRuns(t, scope, tokenRun(task.ID, "planner", 600), tokenRun(task.ID, "planner", 500))
	calls := 0
	runComment(t, dir, scope, task.ID, func(Action) error { calls++; return nil }, 0)
	if calls != 0 {
		t.Fatalf("fire called %d times past the token cap, want 0", calls)
	}
	if got := ticketStatus(t, scope, task.ID); got != "blocked" {
		t.Fatalf("status = %q, want blocked", got)
	}
}

// Under the cap, or another role's tokens, the dispatch goes ahead.
func TestTokenCapIgnoresUnderCapAndOtherRoles(t *testing.T) {
	dir, scope := setup(t, tokenCapBoard)
	task, _ := tasks.Add(scope, "request", nil)
	writeRuns(t, scope, tokenRun(task.ID, "planner", 400), tokenRun(task.ID, "dev", 5000))
	calls := 0
	runComment(t, dir, scope, task.ID, func(Action) error { calls++; return nil }, 1)
	if calls != 1 || ticketStatus(t, scope, task.ID) == "blocked" {
		t.Fatalf("calls = %d status = %q, want a normal dispatch", calls, ticketStatus(t, scope, task.ID))
	}
}
