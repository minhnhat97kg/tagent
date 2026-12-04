package board

import (
	"tagent/internal/roles"
	"tagent/internal/tasks"
)

// triggerKind is how one event kind is turned into dispatches. The board's config
// lists triggers by kind (cfg.Triggers[i].On); the kind says which names a trigger
// runs for and what its target "to" is. A kind that is not registered uses
// defaultTriggerKind: one dispatch per trigger, to the event's own status.
// Action.Trigger stays the trigger's index in cfg.Triggers, so a held dispatch
// in state.Waiting still finds its trigger after a restart.
type triggerKind struct {
	// names are the names a trigger is evaluated for. A mention has one per mentioned role.
	names func(ev tasks.Event) []string
	// to is the trigger's target status for one name; ok=false skips the name.
	to func(dir string, cfg tasks.BoardConfig, ev tasks.Event, name string) (to string, ok bool)
	// finish shapes an action after its default prompt is set; nil keeps it as is.
	finish func(a *Action, t tasks.Task)
}

var defaultTriggerKind = triggerKind{
	names: func(tasks.Event) []string { return []string{""} },
	to:    func(_ string, _ tasks.BoardConfig, ev tasks.Event, _ string) (string, bool) { return ev.To, true },
}

// triggerKinds registers the event kinds that do not use defaultTriggerKind.
var triggerKinds = map[string]triggerKind{
	"mention": mentionTrigger,
}

func triggerKindOf(kind string) triggerKind {
	if k, ok := triggerKinds[kind]; ok {
		return k
	}
	return defaultTriggerKind
}

var mentionTrigger = triggerKind{
	names: func(ev tasks.Event) []string { return ev.Names },
	to: func(dir string, cfg tasks.BoardConfig, _ tasks.Event, name string) (string, bool) {
		// "@pane_role" in prose is not an agent: dispatch only to known ones.
		if _, ok := cfg.Roles[name]; !ok {
			if _, ok := roles.GetIn(dir, name); !ok {
				return "", false
			}
		}
		return name, true
	},
	finish: func(a *Action, t tasks.Task) {
		// A reused pane gets only what it has not seen; a fresh one gets the brief first.
		tail := a.Prompt
		a.Prompt = tasks.Brief(t) + tail + "\n"
		a.CommentCount = len(t.Comments)
		a.ResumePrompt = func(since int) string { return WithSkills(mentionPrompt(t, since, tail), true) }
	},
}
