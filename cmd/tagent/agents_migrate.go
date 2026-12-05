package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"tagent/internal/exitcode"

	"tagent/internal/agents"
	"tagent/internal/tasks"
)

// cmdAgentsMigrate moves roles off the legacy harness, model and effort onto routing tiers.
func cmdAgentsMigrate(args []string, stdout, stderr io.Writer) int {
	wd, _ := os.Getwd()
	fs := flag.NewFlagSet("agents migrate", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dir := fs.String("dir", wd, "repository directory")
	dryRun := fs.Bool("dry-run", false, "print the changes without writing board.yaml")
	if fs.Parse(args) != nil || fs.NArg() != 0 {
		return exitcode.Usage
	}
	p, err := agents.PlanMigration(*dir)
	if err != nil {
		fmt.Fprintln(stderr, "agents migrate:", err)
		return exitcode.Failure
	}
	for _, s := range p.Skipped {
		fmt.Fprintln(stdout, "skipped", s)
	}
	for _, c := range p.Changes {
		from := c.From
		if from == "" {
			from = "no harness"
		}
		line := fmt.Sprintf("%s: %s -> tier %s", c.Role, from, c.Tier)
		if c.Approx {
			line += " (approx: no tier has it; default tier)"
		}
		if c.Created {
			line += " (new board role from profiles.toml)"
		}
		if c.Effort != "" {
			line += fmt.Sprintf(" (effort %s dropped)", c.Effort)
		}
		fmt.Fprintln(stdout, line)
	}
	for _, name := range p.Unused {
		fmt.Fprintf(stdout, "profiles.toml %s: unused, the board role overrides it; kept, delete by hand\n", name)
	}
	switch {
	case len(p.Changes) == 0:
		fmt.Fprintln(stdout, "nothing to do")
	case *dryRun:
		fmt.Fprintln(stdout, "dry run: board.yaml unchanged")
	default:
		if err := agents.ApplyMigration(*dir, p); err != nil {
			fmt.Fprintln(stderr, "agents migrate:", err)
			return exitcode.Failure
		}
		fmt.Fprintf(stdout, "wrote %s\n", tasks.BoardConfigPath(*dir))
	}
	return exitcode.OK
}
