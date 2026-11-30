// Package skill holds the built-in tagent skill: SKILL.md, which teaches agents
// the CLI. internal/skillsrc serves it through the tagent MCP tools.
package skill

import (
	_ "embed"
	"strings"
)

// Name is the built-in skill's name.
const Name = "tagent"

//go:embed SKILL.md
var template string

// Render fills in the binary path the skill tells the agent to call.
func Render(bin string) string {
	return strings.ReplaceAll(template, "{{BIN}}", bin)
}
