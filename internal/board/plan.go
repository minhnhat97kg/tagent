package board

import (
	"fmt"
	"strings"

	"tagent/internal/metrics"
	"tagent/internal/quota"
	"tagent/internal/routing"
	"tagent/internal/tasks"
	"tagent/internal/workflow"
)

// quotaGet is the provider quota a tier role routes by; tests replace it.
var quotaGet = func() quota.Snapshot { return metrics.Usage.Quota() }

// Route picks the harness, model and effort of a tier role for this dispatch. A
// step's own model wins over quota: it keeps the tier's first candidate harness.
// A pick that fails blocks the action through BlockReason.
func Route(a *Action, r tasks.Role, stepModel string) {
	a.Tier = r.Tier
	var c routing.Choice
	cfg, err := routing.Load()
	if err == nil && stepModel != "" {
		c, err = cfg.First(r.Tier)
		c.Model = stepModel
		a.Route = "step model"
	} else if err == nil {
		c, err = cfg.Select(r.Tier, quotaGet(), metrics.Usage.Harness)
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
	pc := planCtx{dir: dir, cfg: cfg, ev: ev, task: t, comment: comment}
	for _, rule := range eventPlanRules {
		a := Action{Dir: dir, Event: ev, Trigger: -1}
		if decided, err := rule(pc, &a); err != nil {
			return nil, err
		} else if decided {
			return []Action{a}, nil
		}
	}
	stOut, decided, err := statusActions(pc)
	if err != nil {
		return nil, err
	}
	if decided {
		return stOut, nil
	}
	out := stOut
	if ev.Kind == "status" && ev.From != ev.To && cfg.Lane(ev.To) == "done" {
		out = append(out, Action{Dir: dir, Event: ev, Trigger: -1, Close: true})
	}
	if ev.Kind == "retry" {
		return out, nil
	}
	tr, err := triggerActions(pc)
	if err != nil {
		return nil, err
	}
	return append(out, tr...), nil
}

// statusActions plans the status-level dispatches of ev: the step it moves to, its
// scout skip, CI repeat block, and run or role action. decided is true when a plan
// rule has settled the event, and out is then the whole answer.
func statusActions(pc planCtx) ([]Action, bool, error) {
	dir, cfg, ev, t, comment := pc.dir, pc.cfg, pc.ev, pc.task, pc.comment
	var out []Action
	if (ev.Kind == "status" && ev.From != ev.To) || ev.Kind == "retry" {
		for _, s := range cfg.Statuses {
			if s.ID != ev.To {
				continue
			}
			a := Action{Dir: dir, Event: ev, Trigger: -1, Agent: s.Role, Role: s.Role, Run: s.Run, Pass: s.Pass, Fail: s.Fail}
			pc.status = s
			decided := false
			for _, rule := range statusPlanRules {
				d, err := rule(pc, &a)
				if err != nil {
					return nil, false, err
				}
				if d {
					decided = true
					break
				}
			}
			if decided {
				return []Action{a}, true, nil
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
					Route(&a, r, s.Model)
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
	return out, false, nil
}

// triggerActions plans the dispatches of the config triggers that match ev.
func triggerActions(pc planCtx) ([]Action, error) {
	dir, cfg, ev, t, comment := pc.dir, pc.cfg, pc.ev, pc.task, pc.comment
	var out []Action
	for i, tr := range cfg.Triggers {
		if tr.On != ev.Kind {
			continue
		}
		kind := triggerKindOf(ev.Kind)
		for _, name := range kind.names(ev) {
			to, ok := kind.to(dir, cfg, ev, name)
			if !ok {
				continue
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
					Route(&a, r, "")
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
			if kind.finish != nil {
				kind.finish(&a, t)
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
