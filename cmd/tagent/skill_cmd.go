package main

import (
	"fmt"
	"io"
	"os"
	"strings"
	"tagent/internal/exitcode"

	"tagent/internal/skillsrc"
	"tagent/internal/tasks"
)

const skillUsage = `usage: tagent skill list
       tagent skill show NAME
       tagent skill search QUERY`

// cmdSkill is the CLI mirror of the skill_list, skill_show and skill_search MCP tools.
func cmdSkill(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, skillUsage)
		return exitcode.Usage
	}
	wd, err := os.Getwd()
	if err != nil {
		fmt.Fprintln(stderr, "skill:", err)
		return exitcode.Failure
	}
	env := skillsrc.Default(tasks.MainRoot(wd))
	switch {
	case args[0] == "list" && len(args) == 1:
		entries, warnings := env.List()
		fmt.Fprint(stdout, skillsrc.Lines(entries, warnings))
		return exitcode.OK
	case args[0] == "search" && len(args) > 1:
		fmt.Fprint(stdout, skillsrc.Lines(env.Search(strings.Join(args[1:], " ")), nil))
		return exitcode.OK
	case args[0] == "show" && len(args) == 2:
		text, err := env.Show(args[1])
		if err != nil {
			fmt.Fprintln(stderr, "skill:", err)
			return exitcode.Failure
		}
		fmt.Fprint(stdout, text)
		return exitcode.OK
	}
	fmt.Fprintln(stderr, skillUsage)
	return exitcode.Usage
}
