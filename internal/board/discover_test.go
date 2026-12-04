package board

import (
	"context"
	"testing"
	"time"

	"tagent/internal/tasks"
)

// Discover reads agent panes through agentPaths on every tick, and a directory it
// returns is run as a board: a ticket moved to a triggering status dispatches.
func TestDiscoverDispatchesAgentPathDirs(t *testing.T) {
	dir, scope := setup(t, "statuses: [{id: todo}, {id: doing}, {id: blocked}, {id: done}]\ntriggers:\n  - on: status\n    when: {to: doing}\n    agent: planner\n")
	task, err := tasks.Add(scope, "request", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := tasks.Move(scope, task.ID, "doing", ""); err != nil {
		t.Fatal(err)
	}
	prev := agentPaths
	agentPaths = func() []string { return []string{dir} }
	defer func() { agentPaths = prev }()

	fired := make(chan Action, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		Discover(ctx, nil, func(a Action) error {
			select {
			case fired <- a:
			default:
			}
			return nil
		})
		close(done)
	}()
	select {
	case a := <-fired:
		if a.Agent != "planner" {
			t.Fatalf("dispatched to %q, want planner", a.Agent)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("agent path dir did not dispatch")
	}
	cancel()
	<-done
}
