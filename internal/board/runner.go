package board

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"time"

	"tagent/internal/tasks"
)

// failure is an async dispatch failure a harness reports after the fire returned.
type failure struct {
	action Action
	err    error
	at     string // ticket status when the dispatch fired
}

// runner is one dispatcher run: the locked state and the seams it drives.
type runner struct {
	ctx      context.Context
	dir      string // main root
	scope    string
	path     string // dispatch.state
	exec     Executor
	live     LivePanes
	s        state
	failures chan failure
	holds    []holdRule
	fires    []fireRule
	onFail   []failureRule
}

// RunExec runs the dispatcher loop until ctx is done, firing through exec. It holds
// the board lock for the whole run; a second dispatcher gets ErrLocked.
func RunExec(ctx context.Context, dir string, exec Executor, live LivePanes) error {
	dir = tasks.MainRoot(dir)
	scope := tasks.Scope(dir)
	base := tasks.BoardDir(scope)
	if err := os.MkdirAll(base, 0700); err != nil {
		return err
	}
	lock, err := os.OpenFile(filepath.Join(base, "dispatch.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return ErrLocked
		}
		return err
	}
	defer syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
	path := filepath.Join(base, "dispatch.state")
	s := state{Fires: map[string][]time.Time{}}
	if b, e := os.ReadFile(path); e == nil {
		if err = json.Unmarshal(b, &s); err != nil {
			return err
		}
	} else if os.IsNotExist(e) {
		s.Since = time.Now().UTC().Add(-time.Minute)
	} else {
		return e
	}
	if s.Fires == nil {
		s.Fires = map[string][]time.Time{}
	}
	r := &runner{
		ctx: ctx, dir: dir, scope: scope, path: path, exec: exec, live: live, s: s,
		failures: make(chan failure, 64),
		holds:    defaultHoldRules, fires: defaultFireRules, onFail: defaultFailureRules,
	}
	return r.run()
}

func (r *runner) save() error {
	b, e := json.Marshal(r.s)
	if e != nil {
		return e
	}
	return tasks.AtomicWrite(r.path, b)
}

func (r *runner) audit(a Action, outcome string) error {
	return tasks.DispatchAudit(r.scope, a.Event.Task, fmt.Sprintf("%s: %s (%s; seq %d trigger %d)", actionTarget(a), outcome, a.Event.Kind, a.Event.Seq, a.Trigger))
}

// onFailure runs the failure rules after a dispatch of role on task failed.
func (r *runner) onFailure(task, role, status string) error {
	for _, rule := range r.onFail {
		if err := rule(r.scope, task, role, status); err != nil {
			return err
		}
	}
	return nil
}

// hold returns why a planned dispatch must wait for a free slot, or "" when it may go.
func (r *runner) hold(a Action, ev tasks.Event, cfg tasks.BoardConfig) string {
	for _, rule := range r.holds {
		if why := rule(r, a, ev, cfg); why != "" {
			return why
		}
	}
	return ""
}

// fireAction runs the fire rules, reserves the hourly rate, saves, and fires one dispatch.
func (r *runner) fireAction(a Action, ev tasks.Event, task tasks.Task, cfg tasks.BoardConfig) error {
	for _, rule := range r.fires {
		why, err := rule(r, a, ev, task, cfg)
		if err != nil {
			return err
		}
		if why != "" {
			return r.audit(a, "suppressed: "+why)
		}
	}
	why, err := r.hourlyRate(ev, task, cfg) // last: it records the fire it allows
	if err != nil {
		return err
	}
	if why != "" {
		return r.audit(a, "suppressed: "+why)
	}
	if err := r.audit(a, "reserved; outcome uncertain"); err != nil {
		return err
	}
	// status is the ticket's status when this dispatch fires: a breaker block only
	// applies if the ticket is still in it, so it never overrides a move made meanwhile.
	status, err := currentStatus(r.scope, ev.Task)
	if err != nil {
		return err
	}
	a.OnError = func(e error) {
		select {
		case r.failures <- failure{a, e, status}:
		case <-r.ctx.Done():
		}
	}
	if e := r.exec.Fire(a); e != nil {
		r.s.LastError = fmt.Sprintf("seq %d trigger %d: %v", ev.Seq, a.Trigger, e)
		if err := r.audit(a, "failure: "+e.Error()); err != nil {
			return err
		}
		if err := r.onFailure(ev.Task, actionTarget(a), status); err != nil {
			return err
		}
	} else {
		if e := tasks.DispatchAudit(r.scope, task.ID, fmt.Sprintf("▶ triggered %s: accepted, not completed (%s; seq %d trigger %d)", actionTarget(a), ev.Kind, ev.Seq, a.Trigger)); e != nil {
			return e
		}
		// An agent working a ticket that still sits in todo moves it to doing here,
		// in code, so it never depends on the agent doing it. Status-driven
		// dispatch (Trigger -1) already arrives in the step's own status.
		if a.Trigger >= 0 && a.Run == "" {
			moveToDoing(r.scope, cfg, task.ID)
		}
	}
	return r.save()
}

// retryWaiting fires held dispatches whose role has a free slot now, oldest first.
func (r *runner) retryWaiting(cfg tasks.BoardConfig) error {
	for i := 0; i < len(r.s.Waiting); {
		w := r.s.Waiting[i]
		drop := func(why string) error {
			r.s.Waiting = slices.Delete(r.s.Waiting, i, i+1)
			if e := r.audit(Action{Event: w.Event, Trigger: w.Trigger, Agent: w.Role}, "dropped: "+why); e != nil {
				return e
			}
			return r.save()
		}
		task, e := tasks.Get(r.scope, w.Event.Task)
		finished := task.Status == "done" || task.Status == "closed"
		if e != nil || finished || ((w.Event.Kind == "status" || w.Event.Kind == "retry") && task.Status != w.Event.To) {
			if err := drop("ticket finished or moved on before its role had a free slot"); err != nil {
				return err
			}
			continue
		}
		actions, e := Actions(r.dir, cfg, w.Event, task)
		if e != nil {
			r.s.LastError = e.Error()
			i++
			continue
		}
		idx := slices.IndexFunc(actions, func(x Action) bool {
			return x.Trigger == w.Trigger && x.Agent == w.Role && !x.Close && x.Advance == "" && x.BlockReason == ""
		})
		if idx < 0 {
			if err := drop("no longer dispatched by the board config"); err != nil {
				return err
			}
			continue
		}
		if r.hold(actions[idx], w.Event, cfg) != "" {
			i++
			continue
		}
		r.s.Waiting = slices.Delete(r.s.Waiting, i, i+1)
		if err := r.fireAction(actions[idx], w.Event, task, cfg); err != nil {
			return err
		}
	}
	return nil
}

// run is the dispatcher loop: drain async failures, retry held dispatches, then
// plan and fire new events, once a second until ctx is done.
func (r *runner) run() error {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		if r.ctx.Err() != nil {
			return nil
		}
		select {
		case f := <-r.failures:
			if err := r.asyncFailure(f); err != nil {
				return err
			}
		default:
		}
		cfg, e := tasks.LoadBoardConfig(r.dir)
		if e != nil {
			r.s.LastError = e.Error()
			if err := r.save(); err != nil {
				return err
			}
		} else {
			if hasTier(cfg) {
				quotaGet() // quota refreshes in the background; calling it keeps the cache warm
			}
			if err := r.retryWaiting(cfg); err != nil {
				return err
			}
			if err := r.events(cfg); err != nil {
				return err
			}
		}
		select {
		case <-r.ctx.Done():
			return nil
		case <-tick.C:
		}
	}
}

func (r *runner) asyncFailure(f failure) error {
	r.s.LastError = f.err.Error()
	if err := r.audit(f.action, "async failure: "+f.err.Error()); err != nil {
		return err
	}
	if err := r.onFailure(f.action.Event.Task, actionTarget(f.action), f.at); err != nil {
		return err
	}
	return r.save()
}

// events plans and acts on every unread event. It returns nil without saving when
// ctx is done mid-way, as the loop did before the split.
func (r *runner) events(cfg tasks.BoardConfig) error {
	events, e := tasks.ReadEvents(r.scope, r.s.LastSeq)
	if e != nil {
		return e
	}
	for _, ev := range events {
		if r.ctx.Err() != nil {
			return nil
		}
		// Reserve the whole event before any fire. After a crash its
		// remaining actions are dropped too: no replay or config-index ambiguity.
		r.s.LastSeq = ev.Seq
		if err := r.save(); err != nil {
			return err
		}
		if ev.Time.Before(r.s.Since) {
			continue
		}
		task, e := tasks.Get(r.scope, ev.Task)
		if e != nil {
			r.s.LastError = e.Error()
			if err := r.save(); err != nil {
				return err
			}
			continue
		}
		if ev.Kind == "status" && ev.To == "done" {
			if e = autoStart(r.dir, task.ID); e != nil {
				r.s.LastError = e.Error()
			}
		}
		actions, e := Actions(r.dir, cfg, ev, task)
		if e != nil {
			r.s.LastError = e.Error()
			if err := r.save(); err != nil {
				return err
			}
			continue
		}
		for _, a := range actions {
			if r.ctx.Err() != nil {
				return nil
			}
			if err := r.act(a, ev, task, cfg); err != nil {
				return err
			}
		}
		// Persist consumption even for events with no matching actions.
		if err := r.save(); err != nil {
			return err
		}
	}
	return nil
}

// act carries out one planned action: a close, a plan-time finish or block, a hold,
// or a dispatch through fireAction.
func (r *runner) act(a Action, ev tasks.Event, task tasks.Task, cfg tasks.BoardConfig) error {
	if a.Close {
		if err := r.audit(a, "reserved; outcome uncertain"); err != nil {
			return err
		}
		outcome := "accepted"
		if e := r.exec.Fire(a); e != nil {
			r.s.LastError = e.Error()
			outcome = "failure: " + e.Error()
		}
		if err := r.audit(a, outcome); err != nil {
			return err
		}
		return r.save()
	}
	if a.Advance != "" {
		if e := tasks.FinishEntry(r.scope, task.ID, a.Advance, a.Note, ev.Seq, false, tasks.MutationOptions{Actor: "board"}); e != nil {
			r.s.LastError = e.Error()
		}
		return r.save()
	}
	if a.BlockReason != "" {
		if a.Event.Kind == "mention" {
			// A mention on an exhausted tier is not a workflow step: it does not move the ticket.
			return r.audit(a, "suppressed: "+a.BlockReason)
		}
		if e := tasks.FinishEntry(r.scope, task.ID, "blocked", a.BlockReason, ev.Seq, true, tasks.MutationOptions{Actor: "system"}); e != nil {
			r.s.LastError = e.Error()
		}
		return r.save()
	}
	if why := r.hold(a, ev, cfg); why != "" {
		r.s.Waiting = append(r.s.Waiting, waiting{Seq: ev.Seq, Trigger: a.Trigger, Role: a.Agent, Event: ev})
		if err := r.audit(a, why); err != nil {
			return err
		}
		return r.save()
	}
	return r.fireAction(a, ev, task, cfg)
}

// moveToDoing moves a todo ticket to the board's first in-progress column; any other
// status is left alone. The "system" actor keeps the move from dispatching again.
func moveToDoing(scope string, cfg tasks.BoardConfig, id string) {
	t, err := tasks.Get(scope, id)
	if err != nil || cfg.Lane(t.Status) != "todo" {
		return
	}
	for _, c := range cfg.Columns {
		if cfg.Lane(c) == "in progress" {
			tasks.Update(scope, id, c, nil, tasks.MutationOptions{Actor: "system"})
			return
		}
	}
}
