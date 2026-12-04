package board

import (
	"fmt"
	"strings"
	"tagent/internal/metrics"
	"tagent/internal/tasks"
)

// loopOwner reports which looped step a hand-back counts against: the step that
// hands the ticket back when it is looped (review -> build), else the step it is
// handed back into when that one is looped (test -> build).
func loopOwner(cfg tasks.BoardConfig, ev tasks.Event) (tasks.Status, bool) {
	if ev.Kind != "status" || ev.From == ev.To || ev.To == "blocked" {
		return tasks.Status{}, false
	}
	from, to := statusByID(cfg, ev.From), statusByID(cfg, ev.To)
	if to.ID == "" || failureOf(cfg, from) != to.ID {
		return tasks.Status{}, false
	}
	if from.MaxLoops > 0 {
		return from, true
	}
	if to.MaxLoops > 0 {
		return to, true
	}
	return tasks.Status{}, false
}

// failureOf is the status a step hands back to on a failure. Workflow steps carry
// it; a legacy board status has none, so it falls back to the earlier status in its
// next list, as legacyWorkflow does.
func failureOf(cfg tasks.BoardConfig, s tasks.Status) string {
	if s.Failure != "" {
		return s.Failure
	}
	if s.Fail != "" {
		return s.Fail
	}
	at := -1
	for i, x := range cfg.Statuses {
		if x.ID == s.ID {
			at = i
		}
	}
	for _, n := range s.Next {
		for i, x := range cfg.Statuses {
			if x.ID == n && i < at && n != "blocked" && n != "todo" && n != "done" {
				return n
			}
		}
	}
	return ""
}

func statusByID(cfg tasks.BoardConfig, id string) tasks.Status {
	for _, s := range cfg.Statuses {
		if s.ID == id {
			return s
		}
	}
	return tasks.Status{}
}

// loopCapBlock counts the hand-backs owned by ev's looped step since it last left
// blocked, and returns a block reason when this one is past the cap.
func loopCapBlock(dir string, cfg tasks.BoardConfig, ev tasks.Event, comment tasks.TaskComment) (string, error) {
	owner, ok := loopOwner(cfg, ev)
	if !ok {
		return "", nil
	}
	history, err := tasks.ReadEvents(tasks.Scope(dir), 0)
	if err != nil {
		return "", err
	}
	count := 0
	for _, e := range history {
		if e.Seq > ev.Seq || e.Task != ev.Task || e.Kind != "status" || e.From == e.To {
			continue
		}
		if e.From == "blocked" {
			count = 0
		}
		if o, ok := loopOwner(cfg, e); ok && o.ID == owner.ID {
			count++
		}
	}
	if count <= owner.MaxLoops {
		return "", nil
	}
	return fmt.Sprintf("%s rejected %d/%d; last findings: %s", owner.ID, count, owner.MaxLoops, excerpt(comment.Body)), nil
}

// maxConsecutiveFailures is how many dispatches in a row may fail for one role on
// one ticket before the ticket is blocked instead of retried again.
const maxConsecutiveFailures = 3

// attempt is one dispatch of a role on a ticket: failed once its sync failure, or
// its later async failure, is in the log. An accepted dispatch that has not failed
// yet counts as ok, so a clean dispatch ends a run of failures.
type attempt struct {
	key, msg string
	failed   bool
}

// tripErrorStorm blocks the ticket once the last maxConsecutiveFailures dispatches of
// role on it all failed. status is the ticket's status when the failing dispatch
// fired; if the ticket has moved since, a person or the flow owns it now, so the
// breaker leaves it alone.
func tripErrorStorm(scope, task, role, status string) error {
	history, err := tasks.ReadEvents(scope, 0)
	if err != nil {
		return err
	}
	var attempts []attempt
	for _, e := range history {
		if e.Task != task {
			continue
		}
		if e.Kind != "dispatch" || dispatchTarget(e.Message) != role {
			continue
		}
		key := dispatchKey(e.Message)
		switch {
		case strings.Contains(e.Message, "async failure: "):
			for i := len(attempts) - 1; i >= 0; i-- {
				if attempts[i].key == key {
					attempts[i].failed, attempts[i].msg = true, e.Message
					break
				}
			}
		case strings.Contains(e.Message, "failure: "):
			attempts = append(attempts, attempt{key, e.Message, true})
		case strings.Contains(e.Message, ": accepted"):
			attempts = append(attempts, attempt{key, "", false})
		}
	}
	count := 0
	for i := len(attempts) - 1; i >= 0 && attempts[i].failed; i-- {
		count++
	}
	if count < maxConsecutiveFailures {
		return nil
	}
	cur, err := tasks.Get(scope, task)
	if err != nil {
		return err
	}
	if cur.Status != status {
		return nil
	}
	seq, err := latestStatusSeq(scope, task)
	if err != nil {
		return err
	}
	last := attempts[len(attempts)-1].msg
	reason := fmt.Sprintf("%s: %d consecutive dispatch failures; last: %s", role, count, excerpt(last))
	return tasks.FinishEntry(scope, task, "blocked", reason, seq, true, tasks.MutationOptions{Actor: "system"})
}

// actionTarget is the role a dispatch runs as; a CI run has no role.
func actionTarget(a Action) string {
	if a.Run != "" {
		return "CI run"
	}
	return a.Agent
}

// dispatchTarget is the role named at the start of a dispatch audit line.
func dispatchTarget(msg string) string {
	msg = strings.TrimPrefix(msg, "▶ triggered ")
	if i := strings.Index(msg, ": "); i >= 0 {
		return msg[:i]
	}
	return ""
}

// dispatchKey is the "(kind; seq N trigger M)" tail that ties a dispatch's sync and
// async audit lines together.
func dispatchKey(msg string) string {
	if i := strings.LastIndex(msg, "("); i >= 0 {
		return msg[i:]
	}
	return msg
}

// currentStatus is the ticket's status now, the baseline a dispatch is checked against.
func currentStatus(scope, task string) (string, error) {
	t, err := tasks.Get(scope, task)
	return t.Status, err
}

// latestStatusSeq is the seq of the ticket's last status or retry event, the
// value tasks.move checks a stale result against.
func latestStatusSeq(scope, task string) (int64, error) {
	history, err := tasks.ReadEvents(scope, 0)
	if err != nil {
		return 0, err
	}
	var latest int64
	for _, ev := range history {
		if ev.Task == task && (ev.Kind == "status" || ev.Kind == "retry") {
			latest = ev.Seq
		}
	}
	return latest, nil
}

func excerpt(body string) string {
	line := strings.TrimSpace(body)
	if i := strings.IndexByte(line, '\n'); i >= 0 {
		line = line[:i]
	}
	if r := []rune(line); len(r) > 200 {
		line = string(r[:200]) + "…"
	}
	return line
}

// roleTokens is what role has used on the ticket, summed over its recorded runs.
func roleTokens(scope, task, role string) int64 {
	var n int64
	for _, r := range metrics.RunsOf(metrics.Usage.State(scope), task) {
		if r.Agent != role {
			continue
		}
		if t, ok := r.Tokens(); ok {
			n += t
		}
	}
	return n
}

// tokenCapBlock blocks the ticket when role has used its token cap on it and reports
// whether it did. The cap is the role's max_tokens, else the board's max_tokens_per_role.
// Like the error-storm breaker it leaves a ticket alone that has left status.
func tokenCapBlock(scope string, cfg tasks.BoardConfig, task, role, status string) (bool, error) {
	limit := cfg.MaxTokensPerRole
	if r, ok := cfg.Roles[role]; ok && r.MaxTokens > 0 {
		limit = r.MaxTokens
	}
	if limit <= 0 {
		return false, nil
	}
	used := roleTokens(scope, task, role)
	if used < limit {
		return false, nil
	}
	cur, err := tasks.Get(scope, task)
	if err != nil {
		return false, err
	}
	if cur.Status != status {
		return true, nil
	}
	seq, err := latestStatusSeq(scope, task)
	if err != nil {
		return false, err
	}
	reason := fmt.Sprintf("%s: token cap reached %d/%d on this ticket", role, used, limit)
	return true, tasks.FinishEntry(scope, task, "blocked", reason, seq, true, tasks.MutationOptions{Actor: "system"})
}
