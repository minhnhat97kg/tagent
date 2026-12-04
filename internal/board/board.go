// Package board dispatches persisted task events. Reservations are saved before
// external side effects; an interrupted fire is deliberately never replayed.
package board

import (
	"context"
	"errors"
	"time"

	"tagent/internal/tasks"
)

type Action struct {
	FreshAfter                                        int
	ResumePrompt                                      func(int) string
	CommentCount                                      int
	OnError                                           func(error)
	Role, Model, Effort, Run, Pass, Fail, BlockReason string
	Dir, ExecDir, Agent, Prompt                       string
	Job                                               string
	Event                                             tasks.Event
	Trigger                                           int
	Close                                             bool   // ticket reached done: close its role panes
	Skip                                              bool   // run job passes without running: a user asked to skip it
	Preset                                            string // harness preset for the spawned agent, e.g. "scout"
	Advance, Note                                     string // finish the entry into Advance without running it (skipped scout)
	Tier, Route                                       string // tier role: the tier, and why this harness:model was picked
	LongLived                                         bool   // role keeps one standing pane across tickets
}

// Executor fires one planned dispatch. The dispatcher calls it only after the plan
// rules, hold rules and fire rules have let the action through.
type Executor interface {
	Fire(Action) error
}

// Fire is a dispatch function; it is an Executor.
type Fire func(Action) error

// Fire calls f, so a plain function can be passed wherever an Executor is wanted.
func (f Fire) Fire(a Action) error { return f(a) }

type state struct {
	LastSeq   int64                  `json:"last_seq"`
	Fires     map[string][]time.Time `json:"fires"`
	LastError string                 `json:"last_error,omitempty"`
	// Since is set when a board starts without a state file: events older than
	// it are history (e.g. tickets copied in from another scope), never fired.
	Since time.Time `json:"since,omitempty"`
	// Waiting holds dispatches held back by max_instances, oldest first.
	Waiting []waiting `json:"waiting,omitempty"`
}

var ErrLocked = errors.New("board dispatcher already running")

func Run(ctx context.Context, dir string, fire Fire) error {
	return RunWith(ctx, dir, fire, nil)
}

// RunWith is Run with live reporting the role panes that max_instances counts.
func RunWith(ctx context.Context, dir string, fire Fire, live LivePanes) error {
	return RunExec(ctx, dir, fire, live)
}
