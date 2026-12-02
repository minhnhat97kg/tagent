// Package board dispatches persisted task events. Reservations are saved before
// external side effects; an interrupted fire is deliberately never replayed.
package board

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"tagent/internal/harnessusage"
	"tagent/internal/quota"
	"tagent/internal/roles"
	"tagent/internal/routing"
	"time"

	"tagent/internal/tasks"
	"tagent/internal/workflow"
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

// quotaGet is the provider quota a tier role routes by; tests replace it.
var quotaGet = quota.Get

// route picks the harness and model of a tier role for this dispatch. A step's own
// model wins over quota: it keeps the tier's first candidate harness. A pick that
// fails blocks the action through BlockReason.
func route(a *Action, r tasks.Role, stepModel string) {
	a.Tier = r.Tier
	var c routing.Choice
	cfg, err := routing.Load()
	if err == nil && stepModel != "" {
		c, err = cfg.First(r.Tier)
		c.Model = stepModel
		a.Route = "step model"
	} else if err == nil {
		c, err = cfg.Select(r.Tier, quotaGet(), harnessusage.Read)
		a.Route = "tier " + r.Tier
		if c.Reason != "" {
			a.Route += ": " + c.Reason + " -> " + c.Harness + ":" + c.Model
		}
	}
	if err != nil {
		a.BlockReason = "routing: " + err.Error()
		return
	}
	a.Role, a.Model = c.Harness, c.Model
	a.Effort = c.Effort // a tier role's effort is its candidate's only; a role's own effort is ignored
	if tasks.ValidateEffort(c.Harness, a.Effort) != nil {
		a.Effort = ""
	}
}

func hasTier(cfg tasks.BoardConfig) bool {
	for _, r := range cfg.Roles {
		if r.Tier != "" {
			return true
		}
	}
	return false
}

type Fire func(Action) error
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
	save := func() error {
		b, e := json.Marshal(s)
		if e != nil {
			return e
		}
		return tasks.AtomicWrite(path, b)
	}
	type failure struct {
		action Action
		err    error
		at     string // ticket status when the dispatch fired
	}
	failures := make(chan failure, 64)
	audit := func(a Action, outcome string) error {
		return tasks.DispatchAudit(scope, a.Event.Task, fmt.Sprintf("%s: %s (%s; seq %d trigger %d)", actionTarget(a), outcome, a.Event.Kind, a.Event.Seq, a.Trigger))
	}
	// fireAction reserves the hourly rate, saves, and fires one dispatch.
	fireAction := func(a Action, ev tasks.Event, task tasks.Task, cfg tasks.BoardConfig) error {
		if a.Run == "" && a.Agent != "" {
			if capped, err := tokenCapBlock(scope, cfg, ev.Task, a.Agent, task.Status); err != nil {
				return err
			} else if capped {
				return audit(a, "suppressed: token cap reached")
			}
		}
		now := time.Now().UTC()
		recent := s.Fires[ev.Task][:0]
		for _, t := range s.Fires[ev.Task] {
			if now.Sub(t) < time.Hour {
				recent = append(recent, t)
			}
		}
		s.Fires[ev.Task] = recent
		allowed := cfg.MaxFiresPerHour == 0 || len(recent) < cfg.MaxFiresPerHour // 0 = no limit
		if allowed {
			s.Fires[ev.Task] = append(recent, now)
		}
		if err := save(); err != nil {
			return err
		}
		if !allowed {
			return audit(a, "suppressed: hourly rate limit; wait then task retry "+task.ID)
		}
		if err := audit(a, "reserved; outcome uncertain"); err != nil {
			return err
		}
		// status is the ticket's status when this dispatch fires: a breaker block only
		// applies if the ticket is still in it, so it never overrides a move made meanwhile.
		status, err := currentStatus(scope, ev.Task)
		if err != nil {
			return err
		}
		a.OnError = func(e error) {
			select {
			case failures <- failure{a, e, status}:
			case <-ctx.Done():
			}
		}
		if e := fire(a); e != nil {
			s.LastError = fmt.Sprintf("seq %d trigger %d: %v", ev.Seq, a.Trigger, e)
			if err := audit(a, "failure: "+e.Error()); err != nil {
				return err
			}
			if err := tripErrorStorm(scope, ev.Task, actionTarget(a), status); err != nil {
				return err
			}
		} else {
			if e := tasks.DispatchAudit(scope, task.ID, fmt.Sprintf("▶ triggered %s: accepted, not completed (%s; seq %d trigger %d)", actionTarget(a), ev.Kind, ev.Seq, a.Trigger)); e != nil {
				return e
			}
			// An agent working a ticket that still sits in todo moves it to doing here,
			// in code, so it never depends on the agent doing it. Status-driven
			// dispatch (Trigger -1) already arrives in the step's own status.
			if a.Trigger >= 0 && a.Run == "" {
				moveToDoing(scope, cfg, task.ID)
			}
		}
		return save()
	}
	// retryWaiting fires held dispatches whose role has a free slot now, oldest first.
	retryWaiting := func(cfg tasks.BoardConfig) error {
		for i := 0; i < len(s.Waiting); {
			w := s.Waiting[i]
			drop := func(why string) error {
				s.Waiting = slices.Delete(s.Waiting, i, i+1)
				if e := audit(Action{Event: w.Event, Trigger: w.Trigger, Agent: w.Role}, "dropped: "+why); e != nil {
					return e
				}
				return save()
			}
			task, e := tasks.Get(scope, w.Event.Task)
			finished := task.Status == "done" || task.Status == "closed"
			if e != nil || finished || ((w.Event.Kind == "status" || w.Event.Kind == "retry") && task.Status != w.Event.To) {
				if err := drop("ticket finished or moved on before its role had a free slot"); err != nil {
					return err
				}
				continue
			}
			actions, e := Actions(dir, cfg, w.Event, task)
			if e != nil {
				s.LastError = e.Error()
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
			if max, _, err := slotFull(dir, cfg, actions[idx], w.Event.Task, live); err != nil || max > 0 {
				i++
				continue
			}
			s.Waiting = slices.Delete(s.Waiting, i, i+1)
			if err := fireAction(actions[idx], w.Event, task, cfg); err != nil {
				return err
			}
		}
		return nil
	}
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		if err = ctx.Err(); err != nil {
			return nil
		}
		select {
		case e := <-failures:
			s.LastError = e.err.Error()
			if err = audit(e.action, "async failure: "+e.err.Error()); err != nil {
				return err
			}
			if err = tripErrorStorm(scope, e.action.Event.Task, actionTarget(e.action), e.at); err != nil {
				return err
			}
			if err = save(); err != nil {
				return err
			}
		default:
		}
		cfg, e := tasks.LoadBoardConfig(dir)
		if e != nil {
			s.LastError = e.Error()
			if err = save(); err != nil {
				return err
			}
		} else {
			if hasTier(cfg) {
				quotaGet() // quota refreshes in the background; calling it keeps the cache warm
			}
			if err = retryWaiting(cfg); err != nil {
				return err
			}
			events, e := tasks.ReadEvents(scope, s.LastSeq)
			if e != nil {
				return e
			}
			for _, ev := range events {
				if ctx.Err() != nil {
					return nil
				}
				// Reserve the whole event before any fire. After a crash its
				// remaining actions are dropped too: no replay or config-index ambiguity.
				s.LastSeq = ev.Seq
				if err = save(); err != nil {
					return err
				}
				if ev.Time.Before(s.Since) {
					continue
				}
				task, e := tasks.Get(scope, ev.Task)
				if e != nil {
					s.LastError = e.Error()
					if err = save(); err != nil {
						return err
					}
					continue
				}
				if ev.Kind == "status" && ev.To == "done" {
					if e = autoStart(dir, task.ID); e != nil {
						s.LastError = e.Error()
					}
				}
				actions, e := Actions(dir, cfg, ev, task)
				if e != nil {
					s.LastError = e.Error()
					if err = save(); err != nil {
						return err
					}
					continue
				}
				for _, a := range actions {
					if ctx.Err() != nil {
						return nil
					}
					if a.Close {
						if err = audit(a, "reserved; outcome uncertain"); err != nil {
							return err
						}
						e = fire(a)
						outcome := "accepted"
						if e != nil {
							s.LastError = e.Error()
							outcome = "failure: " + e.Error()
						}
						if err = audit(a, outcome); err != nil {
							return err
						}
						if err = save(); err != nil {
							return err
						}
						continue
					}
					if a.Advance != "" {
						if e = tasks.FinishEntry(scope, task.ID, a.Advance, a.Note, ev.Seq, false, tasks.MutationOptions{Actor: "board"}); e != nil {
							s.LastError = e.Error()
						}
						if err = save(); err != nil {
							return err
						}
						continue
					}
					if a.BlockReason != "" {
						if a.Event.Kind == "mention" {
							// A mention on an exhausted tier is not a workflow step: it does not move the ticket.
							if err = audit(a, "suppressed: "+a.BlockReason); err != nil {
								return err
							}
							continue
						}
						if e = tasks.FinishEntry(scope, task.ID, "blocked", a.BlockReason, ev.Seq, true, tasks.MutationOptions{Actor: "system"}); e != nil {
							s.LastError = e.Error()
						}
						if err = save(); err != nil {
							return err
						}
						continue
					}
					max, running, serr := slotFull(dir, cfg, a, ev.Task, live)
					if serr != nil || max > 0 {
						why := fmt.Sprintf("waiting: role %s at max_instances %d (running: %s)", a.Agent, max, ticketList(running))
						if serr != nil {
							why = fmt.Sprintf("waiting: cannot read role %s panes: %v", a.Agent, serr)
						}
						s.Waiting = append(s.Waiting, waiting{Seq: ev.Seq, Trigger: a.Trigger, Role: a.Agent, Event: ev})
						if err = audit(a, why); err != nil {
							return err
						}
						if err = save(); err != nil {
							return err
						}
						continue
					}
					if err = fireAction(a, ev, task, cfg); err != nil {
						return err
					}
				}
				// Persist consumption even for events with no matching actions.
				if err = save(); err != nil {
					return err
				}
			}
		}
		select {
		case <-ctx.Done():
			return nil
		case <-tick.C:
		}
	}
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

func match(filter, value string) bool { return filter == "" || filter == "*" || filter == value }
func Actions(dir string, cfg tasks.BoardConfig, ev tasks.Event, t tasks.Task) ([]Action, error) {
	var err error
	cfg, err = tasks.ConfigForTask(dir, cfg, t)
	if err != nil {
		return nil, err
	}
	if ev.Actor == "system" || t.Status == "closed" { // closed never fires or starts
		return nil, nil
	}
	// A ticket whose dependencies are not done is never dispatched: the CLI, the
	// TUI and the web already refuse to start it, so this only catches events
	// written by an older client or a script.
	if ev.Kind == "status" || ev.Kind == "retry" {
		if len(tasks.OpenNeeds(tasks.Scope(dir), t)) > 0 {
			return nil, nil
		}
	}
	var comment tasks.TaskComment
	for _, c := range t.Comments {
		if c.ID == ev.CommentID {
			comment = c
			break
		}
	}
	names := []string{""}
	if ev.Kind == "mention" {
		names = ev.Names
	}
	var out []Action
	if ev.Kind == "retry" {
		if ev.To != t.Status {
			return nil, nil
		}
		history, err := tasks.ReadEvents(tasks.Scope(dir), ev.Seq)
		if err != nil {
			return nil, err
		}
		for _, e := range history {
			if e.Task == ev.Task && e.Kind == "status" {
				return nil, nil
			}
		}
	}
	if ev.Kind == "status" && ev.From != ev.To {
		// A hand-back past max_loops blocks instead of running the step again.
		why, err := loopCapBlock(dir, cfg, ev, comment)
		if err != nil {
			return nil, err
		}
		if why != "" {
			return []Action{{Dir: dir, Event: ev, Trigger: -1, BlockReason: why}}, nil
		}
	}
	if (ev.Kind == "status" && ev.From != ev.To) || ev.Kind == "retry" {
		for _, s := range cfg.Statuses {
			if s.ID != ev.To {
				continue
			}
			a := Action{Dir: dir, Event: ev, Trigger: -1, Agent: s.Role, Role: s.Role, Run: s.Run, Pass: s.Pass, Fail: s.Fail}
			if s.Uses == "scout" {
				if why := scoutSkip(t, s.Job); why != "" && len(s.Next) > 0 {
					a.Advance, a.Note = s.Next[0], "Scout skipped: "+why
					return []Action{a}, nil
				}
				a.Preset = "scout"
			}
			// A run failing with the same output as its last run would only send dev around again.
			if s.Role != "" && repeatedFailure(t, comment) {
				a.BlockReason = fmt.Sprintf("Status %s: the same CI failure as the previous run; not sending it back to dev", s.ID)
				return []Action{a}, nil
			}
			if s.Run != "" {
				a.Skip = userSkip(t)
			}
			a.FreshAfter = 3
			if r, ok := cfg.Roles[s.Role]; ok {
				if r.FreshAfter != nil {
					a.FreshAfter = *r.FreshAfter
				} else if r.LongLived {
					a.FreshAfter = 0
				}
				a.LongLived = r.LongLived
				a.Role = r.Agent
				a.Model = r.Model
				a.Effort = r.Effort
				if r.Tier != "" {
					route(&a, r, s.Model)
				}
			}
			if s.FreshAfter != nil {
				a.FreshAfter = *s.FreshAfter
			}
			a.Job = s.Job
			if s.Model != "" {
				a.Model = s.Model
			}
			a.Run = workflow.Expand(a.Run, t.Inputs, t.Outputs, t.ID, t.Title)
			next := s.Next
			if next == nil {
				next = cfg.Columns
			}
			a.Prompt = statusPrompt(t, s, ev, next, -1)
			if memo := tasks.MemoryPrompt(tasks.Scope(dir), t, cfg.Memory); memo != "" {
				a.Prompt += "\n" + memo
			}
			a.CommentCount = len(t.Comments)
			scope := tasks.Scope(dir)
			a.ResumePrompt = func(since int) string {
				full := statusPrompt(t, s, ev, next, since)
				unseen := len(t.Comments) - since
				if !cfg.Memory.Inject || since < 0 || unseen <= tasks.MemoryLongHistory {
					return full
				}
				memo := tasks.MemoryPrompt(scope, t, cfg.Memory)
				if memo == "" {
					return full
				}
				// Long history: the newest unseen comment, the cited-ticket recall, and a pointer to the rest.
				recent := t
				recent.Comments = t.Comments[len(t.Comments)-1:]
				return statusPrompt(recent, s, ev, next, 0) +
					fmt.Sprintf("%d earlier comments omitted; run `tagent task show %s --all` to read them.\n", unseen-1, t.ID) +
					memo
			}
			if isCIFailure(comment) {
				// A CI bounce goes back to the pane that wrote the code, with the full log.
				a.FreshAfter = 0
				note := ciLogNote(dir, t, comment)
				a.Prompt += note
				resume := a.ResumePrompt
				a.ResumePrompt = func(since int) string { return resume(since) + note }
			}
			if s.Role != "" || s.Run != "" {
				out = append(out, a)
			}
		}
	}
	if ev.Kind == "status" && ev.From != ev.To && cfg.Lane(ev.To) == "done" {
		out = append(out, Action{Dir: dir, Event: ev, Trigger: -1, Close: true})
	}
	if ev.Kind == "retry" {
		return out, nil
	}
	for i, tr := range cfg.Triggers {
		if tr.On != ev.Kind {
			continue
		}
		for _, name := range names {
			to := ev.To
			if ev.Kind == "mention" {
				to = name
				// "@pane_role" in prose is not an agent: dispatch only to known ones.
				if _, ok := cfg.Roles[name]; !ok {
					if _, ok := roles.GetIn(dir, name); !ok {
						continue
					}
				}
			}
			if !match(tr.When.To, to) || !match(tr.When.From, ev.From) || !match(tr.When.Actor, ev.Actor) {
				continue
			}
			values := map[string]string{"task.id": t.ID, "task.title": t.Title, "task.text": t.Text, "task.status": t.Status, "task.due": t.Due, "task.assignees": strings.Join(t.Assignees, ","), "event.kind": ev.Kind, "event.actor": ev.Actor, "event.from": ev.From, "event.to": to, "event.name": name, "comment.body": comment.Body, "comment.author": comment.Author}
			expand := func(s string) string { return expand(s, values) }
			a := Action{Dir: dir, Agent: expand(tr.Agent), Prompt: expand(tr.Prompt), Event: ev, Trigger: i}
			if r, ok := cfg.Roles[a.Agent]; ok {
				a.Role = r.Agent
				a.Model = r.Model
				a.Effort = r.Effort
				a.LongLived = r.LongLived
				if r.Tier != "" {
					route(&a, r, "")
				}
			}
			target := a.Agent
			if target == "" {
				return nil, fmt.Errorf("empty trigger target")
			}
			if ev.Actor == target {
				continue
			}
			if a.Prompt == "" {
				a.Prompt = fmt.Sprintf("Task %s (%s): %s changed by %s. Read `tagent task show %s` and reply with `tagent task comment %s <text>`.", t.ID, t.Title, ev.Kind, ev.Actor, t.ID, t.ID)
			}
			if ev.Kind == "mention" {
				// A reused pane gets only what it has not seen; a fresh one gets the brief first.
				tail := a.Prompt
				a.Prompt = tasks.Brief(t) + tail + "\n"
				a.CommentCount = len(t.Comments)
				a.ResumePrompt = func(since int) string { return WithSkills(mentionPrompt(t, since, tail), true) }
			}
			out = append(out, a)
		}
	}
	return out, nil
}
func expand(s string, values map[string]string) string {
	// One pass: inserted task/comment text is data, never another template.
	var b strings.Builder
	for {
		i := strings.Index(s, "{{")
		if i < 0 {
			b.WriteString(s)
			break
		}
		b.WriteString(s[:i])
		s = s[i+2:]
		j := strings.Index(s, "}}")
		if j < 0 {
			b.WriteString("{{" + s)
			break
		}
		b.WriteString(values[strings.TrimSpace(s[:j])])
		s = s[j+2:]
	}
	return b.String()
}
