package board

import (
	"context"
	"errors"
	"testing"
	"time"

	"tagent/internal/tasks"
)

// Three consecutive dispatch failures for one ticket and role must trip the ticket to blocked.
func TestThreeConsecutiveDispatchFailuresBlockTicket(t *testing.T) {
	dir, scope := setup(t, `max_fires_per_hour: 10
triggers:
  - on: comment
    agent: planner
`)
	task, _ := tasks.Add(scope, "request", nil)
	calls := 0
	fail := func(Action) error { calls++; return errors.New("harness unavailable") }
	for i := 0; i < 3; i++ {
		if err := tasks.Comment(scope, task.ID, "user", "try again", nil); err != nil {
			t.Fatal(err)
		}
		runUntilFired(t, dir, fail, 1)
	}
	if calls != 3 {
		t.Fatalf("fire called %d times, want 3", calls)
	}
	got, _ := tasks.Get(scope, task.ID)
	if got.Status != "blocked" {
		t.Fatalf("status = %q after 3 consecutive dispatch failures, want blocked", got.Status)
	}
}

const errorStormBoard = `max_fires_per_hour: 10
triggers:
  - on: comment
    agent: planner
`

// runComment posts a comment on the ticket and runs the board once.
func runComment(t *testing.T, dir, scope, id string, fire Fire, fired int) {
	t.Helper()
	if err := tasks.Comment(scope, id, "user", "try again", nil); err != nil {
		t.Fatal(err)
	}
	runUntilFired(t, dir, fire, fired)
}

// runUntilFired runs the board until the expected dispatch has fired and its
// failure was recorded. Stopping on the count, not a timer, keeps the test stable
// on a loaded machine; the 5s context only caps a dispatch that never fires.
func runUntilFired(t *testing.T, dir string, fire Fire, fired int) {
	t.Helper()
	ctx, stop := context.WithTimeout(context.Background(), 5*time.Second)
	defer stop()
	count := 0
	if err := Run(ctx, dir, func(a Action) error {
		err := fire(a)
		count++
		if count >= fired {
			defer stop()
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

func ticketStatus(t *testing.T, scope, id string) string {
	t.Helper()
	got, err := tasks.Get(scope, id)
	if err != nil {
		t.Fatal(err)
	}
	return got.Status
}

// An accepted dispatch ends a run of failures: fail, fail, accepted, fail stays under the cap.
func TestAcceptedDispatchResetsErrorStorm(t *testing.T) {
	dir, scope := setup(t, errorStormBoard)
	task, _ := tasks.Add(scope, "request", nil)
	for _, fail := range []bool{true, true, false, true} {
		runComment(t, dir, scope, task.ID, func(Action) error {
			if fail {
				return errors.New("harness unavailable")
			}
			return nil
		}, 1)
	}
	if got := ticketStatus(t, scope, task.ID); got == "blocked" {
		t.Fatal("blocked after fail, fail, accepted, fail; the accepted dispatch should have reset the run")
	}
}

// Failures count per role: an accepted reviewer dispatch does not reset the planner's run.
func TestErrorStormCountsPerRole(t *testing.T) {
	dir, scope := setup(t, `max_fires_per_hour: 10
triggers:
  - on: comment
    agent: planner
  - on: comment
    agent: reviewer
`)
	task, _ := tasks.Add(scope, "request", nil)
	planner, reviewer := 0, 0
	for i := 0; i < 3; i++ {
		runComment(t, dir, scope, task.ID, func(a Action) error {
			if a.Agent == "planner" {
				planner++
				return errors.New("harness unavailable")
			}
			reviewer++
			return nil
		}, 2)
	}
	if planner != 3 || reviewer < 2 {
		t.Fatalf("fires: planner %d, reviewer %d; want planner 3, reviewer >= 2", planner, reviewer)
	}
	if got := ticketStatus(t, scope, task.ID); got != "blocked" {
		t.Fatalf("status = %q after 3 planner failures with reviewer accepted in between, want blocked", got)
	}
}

// Async failures reported after an accepted dispatch count as failures, not resets.
func TestAsyncFailuresTripErrorStorm(t *testing.T) {
	dir, scope := setup(t, errorStormBoard)
	task, _ := tasks.Add(scope, "request", nil)
	for i := 0; i < 3; i++ {
		if err := tasks.Comment(scope, task.ID, "user", "try again", nil); err != nil {
			t.Fatal(err)
		}
	}
	// Async failures are handled one per second, so the run needs more than 3s.
	ctx, stop := context.WithTimeout(context.Background(), 4500*time.Millisecond)
	defer stop()
	if err := Run(ctx, dir, func(a Action) error {
		a.OnError(errors.New("pane lost"))
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if got := ticketStatus(t, scope, task.ID); got != "blocked" {
		t.Fatalf("status = %q after 3 async dispatch failures, want blocked", got)
	}
}

// A move made while the failing dispatch ran is not overridden by the breaker.
func TestErrorStormDoesNotOverrideMove(t *testing.T) {
	dir, scope := setup(t, errorStormBoard)
	task, _ := tasks.Add(scope, "request", nil)
	for i := 0; i < 2; i++ {
		runComment(t, dir, scope, task.ID, func(Action) error { return errors.New("harness unavailable") }, 1)
	}
	runComment(t, dir, scope, task.ID, func(Action) error {
		if err := tasks.Move(scope, task.ID, "done", "human move", tasks.MutationOptions{Actor: "user"}); err != nil {
			t.Fatal(err)
		}
		return errors.New("harness unavailable")
	}, 1)
	if got := ticketStatus(t, scope, task.ID); got == "blocked" {
		t.Fatal("third failure blocked the ticket over a human move made while it ran")
	}
}
