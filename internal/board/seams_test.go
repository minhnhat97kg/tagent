package board

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"tagent/internal/tasks"
)

// Worked example of the board seams, read this before adding one:
//   - a trigger kind is registered in triggerKinds and turns events of its kind into dispatches (triggers.go);
//   - a fire rule is a fireRule in the runner's fires list and may suppress a dispatch, audited (rules.go);
//   - the Executor is what actually fires a dispatch; the runner only calls it (board.go).
// The test below wires one of each by hand and checks that the rule decides the fire.

// recordExec is an Executor that records every fire instead of running an agent.
type recordExec struct{ fired []Action }

func (e *recordExec) Fire(a Action) error {
	e.fired = append(e.fired, a)
	return nil
}

// It swaps the global triggerKinds entry, so it must not run with t.Parallel.
func TestSeamsDummyTriggerAndRule(t *testing.T) {
	dir, scope := setup(t, "")
	// A dummy trigger kind: an event of kind "dummy" dispatches to the trigger's agent once.
	// The config is built in code: the config loader only accepts the built-in kinds.
	triggerKinds["dummy"] = triggerKind{
		names: func(tasks.Event) []string { return []string{""} },
		to:    func(_ string, _ tasks.BoardConfig, ev tasks.Event, _ string) (string, bool) { return ev.To, true },
	}
	t.Cleanup(func() { delete(triggerKinds, "dummy") })

	task, err := tasks.Add(scope, "request", nil)
	if err != nil {
		t.Fatal(err)
	}
	cfg := tasks.BoardConfig{Triggers: []tasks.Trigger{{On: "dummy", Agent: "planner"}}}
	ev := tasks.Event{Kind: "dummy", To: task.Status, Actor: "user", Task: task.ID, Seq: 1}
	actions, err := Actions(dir, cfg, ev, task)
	if err != nil {
		t.Fatal(err)
	}
	if len(actions) != 1 || actions[0].Agent != "planner" || actions[0].Trigger != 0 {
		t.Fatalf("dummy trigger should plan one planner dispatch at index 0, got %+v", actions)
	}

	// A dummy fire rule: it suppresses dispatches of trigger 0 and lets the rest fire.
	deny := func(_ *runner, a Action, _ tasks.Event, _ tasks.Task, _ tasks.BoardConfig) (string, error) {
		if a.Trigger == 0 {
			return "dummy rule", nil
		}
		return "", nil
	}
	exec := &recordExec{}
	if err := os.MkdirAll(tasks.BoardDir(scope), 0700); err != nil {
		t.Fatal(err)
	}
	r := &runner{
		ctx: context.Background(), dir: dir, scope: scope, exec: exec,
		path:     filepath.Join(tasks.BoardDir(scope), "dispatch.state"),
		s:        state{Fires: map[string][]time.Time{}},
		failures: make(chan failure, 1),
		fires:    []fireRule{deny},
	}
	if err := r.fireAction(actions[0], ev, task, cfg); err != nil {
		t.Fatal(err)
	}
	if len(exec.fired) != 0 {
		t.Fatalf("suppressed dispatch reached the executor: %+v", exec.fired)
	}
	events, err := tasks.ReadEvents(scope, 0)
	if err != nil {
		t.Fatal(err)
	}
	suppressed := false
	for _, e := range events {
		suppressed = suppressed || (e.Kind == "dispatch" && strings.Contains(e.Message, "suppressed: dummy rule"))
	}
	if !suppressed {
		t.Fatal("suppression was not audited")
	}

	// Without the rule the same action fires once through the executor.
	r.fires = nil
	if err := r.fireAction(actions[0], ev, task, cfg); err != nil {
		t.Fatal(err)
	}
	if len(exec.fired) != 1 || exec.fired[0].Agent != "planner" {
		t.Fatalf("allowed dispatch should fire once to planner, got %+v", exec.fired)
	}
}
