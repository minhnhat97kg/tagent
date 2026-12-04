package mcpserve

import (
	"tagent/internal/skillsrc"
	"tagent/internal/tasks"
)

// SkillTools serve the skills of the project and the user: the built-in one and the
// public catalog. Agents load a skill with skill_show; nothing is read from harness
// skill dirs. It returns skill_list, skill_show and skill_search.
func SkillTools() []Tool {
	env := func(wd string) skillsrc.Env { return skillsrc.Default(tasks.MainRoot(wd)) }
	return []Tool{
		{
			Name:        "skill_list",
			Description: "List the skills you can load: your custom skills, the built-in tagent skill and the public catalog.",
			InputSchema: Schema([]string{}, map[string]any{}),
			Run: func(wd string, a map[string]any) (string, error) {
				entries, warnings := env(wd).List()
				return skillsrc.Lines(entries, warnings), nil
			},
		},
		{
			Name:        "skill_show",
			Description: "Show a skill by name from skill_list. Follow the returned text; do not look for skill files on disk.",
			InputSchema: Schema([]string{"name"}, map[string]any{"name": Str("Skill name, as skill_list shows it")}),
			Run: func(wd string, a map[string]any) (string, error) {
				return env(wd).Show(ArgStr(a, "name"))
			},
		},
		{
			Name:        "skill_search",
			Description: "Find skills whose name or description contains the query.",
			InputSchema: Schema([]string{"query"}, map[string]any{"query": Str("Words to look for")}),
			Run: func(wd string, a map[string]any) (string, error) {
				return skillsrc.Lines(env(wd).Search(ArgStr(a, "query")), nil), nil
			},
		},
	}
}
