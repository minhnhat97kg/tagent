package board

import (
	"fmt"
	"time"

	"tagent/internal/tasks"
)

// The board's caps and breakers are rules. Each kind runs at one point of the
// dispatch pipeline, and the lists below fix the order. Behaviour depends on that
// order, so a new rule goes in the position its effect needs, never at the end by default.
//
//	plan    (Actions)         eventPlanRules, then statusPlanRules per matching status:
//	                          a rule may decide the event as a BlockReason or an Advance.
//	hold    (act, retryWaiting) holdRules: a dispatch that a rule holds goes to state.Waiting.
//	fire    (fireAction)      fireRules in order: a rule may suppress the dispatch, audited;
//	                          then hourlyRate, which records the fire, so it is always last.
//	failure (after a fire)    failureRules: run after a failed dispatch or async failure.

// planCtx is what a plan rule sees. status is set only for status-level rules.
type planCtx struct {
	dir     string
	cfg     tasks.BoardConfig
	ev      tasks.Event
	task    tasks.Task
	comment tasks.TaskComment
	status  tasks.Status
}

// planRule decides a at plan time. It sets a.BlockReason or a.Advance and returns true
// when the plan stops there; the action then goes out alone.
type planRule func(c planCtx, a *Action) (bool, error)

// holdRule returns why a planned dispatch must wait for a free slot, or "".
type holdRule func(r *runner, a Action, ev tasks.Event, cfg tasks.BoardConfig) string

// fireRule returns why a planned dispatch is suppressed at fire time, or "" to let it fire.
type fireRule func(r *runner, a Action, ev tasks.Event, task tasks.Task, cfg tasks.BoardConfig) (string, error)

// failureRule reacts to a failed dispatch of role on task while the ticket is in status.
type failureRule func(scope, task, role, status string) error

var eventPlanRules = []planRule{loopCapRule}
var statusPlanRules = []planRule{scoutRule, repeatedFailureRule}
var defaultHoldRules = []holdRule{slotRule}
var defaultFireRules = []fireRule{tokenCapRule}
var defaultFailureRules = []failureRule{tripErrorStorm}

// loopCapRule blocks a hand-back past its looped step's max_loops.
func loopCapRule(c planCtx, a *Action) (bool, error) {
	if c.ev.Kind != "status" || c.ev.From == c.ev.To {
		return false, nil
	}
	why, err := loopCapBlock(c.dir, c.cfg, c.ev, c.comment)
	if err != nil || why == "" {
		return false, err
	}
	a.BlockReason = why
	return true, nil
}

// scoutRule advances a scout step past without running it when its job is skippable,
// and otherwise marks the action as a scout preset.
func scoutRule(c planCtx, a *Action) (bool, error) {
	if c.status.Uses != "scout" {
		return false, nil
	}
	if why := scoutSkip(c.task, c.status.Job); why != "" && len(c.status.Next) > 0 {
		a.Advance, a.Note = c.status.Next[0], "Scout skipped: "+why
		return true, nil
	}
	a.Preset = "scout"
	return false, nil
}

// repeatedFailureRule blocks a CI bounce that repeats the previous run's failure.
func repeatedFailureRule(c planCtx, a *Action) (bool, error) {
	if c.status.Role == "" || !repeatedFailure(c.task, c.comment) {
		return false, nil
	}
	a.BlockReason = fmt.Sprintf("Status %s: the same CI failure as the previous run; not sending it back to dev", c.status.ID)
	return true, nil
}

// slotRule holds a pane dispatch while its role is at max_instances, or while its panes
// cannot be read.
func slotRule(r *runner, a Action, ev tasks.Event, cfg tasks.BoardConfig) string {
	max, running, err := slotFull(r.dir, cfg, a, ev.Task, r.live)
	if err != nil {
		return fmt.Sprintf("waiting: cannot read role %s panes: %v", a.Agent, err)
	}
	if max > 0 {
		return fmt.Sprintf("waiting: role %s at max_instances %d (running: %s)", a.Agent, max, ticketList(running))
	}
	return ""
}

// tokenCapRule suppresses a role's agent dispatch once its token cap is used on the ticket.
func tokenCapRule(r *runner, a Action, ev tasks.Event, task tasks.Task, cfg tasks.BoardConfig) (string, error) {
	if a.Run != "" || a.Agent == "" {
		return "", nil
	}
	capped, err := tokenCapBlock(r.scope, cfg, ev.Task, a.Agent, task.Status)
	if err != nil {
		return "", err
	}
	if capped {
		return "token cap reached", nil
	}
	return "", nil
}

// hourlyRate caps the fires of one ticket per hour. It is not a fire rule: it records
// the fire it allows, so it runs last, after every fire rule has let the dispatch through.
// It prunes the window and saves before the dispatch is audited.
func (r *runner) hourlyRate(ev tasks.Event, task tasks.Task, cfg tasks.BoardConfig) (string, error) {
	now := time.Now().UTC()
	recent := r.s.Fires[ev.Task][:0]
	for _, t := range r.s.Fires[ev.Task] {
		if now.Sub(t) < time.Hour {
			recent = append(recent, t)
		}
	}
	r.s.Fires[ev.Task] = recent
	allowed := cfg.MaxFiresPerHour == 0 || len(recent) < cfg.MaxFiresPerHour // 0 = no limit
	if allowed {
		r.s.Fires[ev.Task] = append(recent, now)
	}
	if err := r.save(); err != nil {
		return "", err
	}
	if !allowed {
		return "hourly rate limit; wait then task retry " + task.ID, nil
	}
	return "", nil
}
