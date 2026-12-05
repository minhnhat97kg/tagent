package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"tagent/internal/agentcli"
	"tagent/internal/exitcode"
	"text/tabwriter"
	"time"

	"tagent/internal/queue"
	"tagent/internal/spawn"
	"tagent/internal/tmux"
	"tagent/internal/workplace"
)

// ─── fanout / compare: best-of-N ─────────────────────────────────────────

// cmdFanout runs the same prompt in N agents, each in its own worktree, so
// you can compare the attempts and merge the best one.
func cmdFanout(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("fanout", flag.ContinueOnError)
	fs.SetOutput(stderr)
	n := fs.Int("n", 3, "number of attempts")
	base := fs.String("name", "try", "name prefix: <name>-1, <name>-2, …")
	role := fs.String("role", "", "role for every attempt")
	agent := fs.String("agent", "", "agent command")
	wait := fs.Bool("wait", false, "wait for all, then print the comparison")
	timeout := fs.Duration("timeout", 30*time.Minute, "with --wait: give up after")
	if err := fs.Parse(args); err != nil {
		return exitcode.Usage
	}
	prompt := strings.Join(fs.Args(), " ")
	if prompt == "" || *n < 1 {
		fmt.Fprintln(stderr, `usage: tagent fanout [-n 3] [--name try] [--role r] [--wait] "prompt"`)
		return exitcode.Usage
	}
	var panes []string
	for i := 1; i <= *n; i++ {
		name := fmt.Sprintf("%s-%d", *base, i)
		pane, warn, err := spawn.Agent(spawn.Opts{Name: name, Agent: *agent, Role: *role, Worktree: true, Wait: true})
		if err != nil {
			fmt.Fprintf(stderr, "fanout: %s: %v\n", name, err)
			return exitcode.Failure
		}
		if warn != "" {
			fmt.Fprintf(stderr, "fanout: %s\n", warn)
		}
		panes = append(panes, pane)
		fmt.Fprintf(stdout, "%s → %s\n", name, pane)
	}
	for _, p := range panes {
		spawn.SendText(p, prompt)
	}
	if !*wait {
		fmt.Fprintf(stdout, "running; compare with: tagent compare %s\n", *base)
		return exitcode.OK
	}
	deadline := time.Now().Add(*timeout)
	for _, p := range panes {
		if st := waitStopped(p, time.Until(deadline)); st == "" {
			fmt.Fprintf(stderr, "fanout: timed out waiting for %s\n", p)
			return exitcode.Timeout
		}
	}
	return cmdCompare([]string{*base}, stdout, stderr)
}

// cmdCompare lists the attempts <base>-* side by side: status and what each
// changed, with the commands to keep one.
func cmdCompare(args []string, stdout, stderr io.Writer) int {
	if len(args) != 1 {
		fmt.Fprintln(stderr, "usage: tagent compare <name-prefix>")
		return exitcode.Usage
	}
	wd, _ := os.Getwd()
	repo, _, _, err := workplace.Paths(wd, "x")
	if err != nil {
		fmt.Fprintln(stderr, "compare:", err)
		return exitcode.Failure
	}
	dirs, _ := filepath.Glob(filepath.Join(repo, workplace.Dir, args[0]+"-*"))
	if len(dirs) == 0 {
		fmt.Fprintf(stderr, "compare: no worktrees %s-* in %s\n", args[0], repo)
		return exitcode.Failure
	}
	head, _ := spawn.Git(repo, "rev-parse", "HEAD")
	w := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "ATTEMPT\tSTATUS\tCHANGES")
	for _, d := range dirs {
		name := filepath.Base(d)
		status := "closed"
		if pane := tmux.ResolvePane(name); pane != name {
			status = agentcli.DisplayStatus(tmux.ParsePaneStatus(tmux.GetPaneOptionValue(pane, tmux.PaneStatusOpt)), tmux.GetPaneOptionValue(pane, tmux.PaneUnseen) == "1")
		}
		spawn.Git(d, "add", "-N", ".")
		stat, _ := spawn.Git(d, "diff", "--shortstat", head)
		if stat == "" {
			stat = "no changes"
		}
		fmt.Fprintf(w, "%s\t%s\t%s\n", name, status, strings.TrimSpace(stat))
	}
	w.Flush()
	fmt.Fprintf(stdout, "\nreview:  tagent diff <attempt>\nkeep:    tagent merge <attempt> --discard\ndrop:    tagent discard <attempt>\n")
	return exitcode.OK
}

// waitStopped waits until pane has run and stopped (idle/done/error/
// waiting); "" on timeout or when the pane is gone.
func waitStopped(pane string, timeout time.Duration) tmux.PaneStatus {
	start := time.Now()
	sawActive := false
	for time.Since(start) < timeout {
		if _, alive := tmux.PaneSessionName(pane); !alive {
			return ""
		}
		st := tmux.ParsePaneStatus(tmux.GetPaneOptionValue(pane, tmux.PaneStatusOpt))
		sawActive = sawActive || st == tmux.StatusRunning || st == tmux.StatusBackground
		if agentcli.WaitReached("stopped", st) && (sawActive || time.Since(start) > agentcli.WaitGrace) {
			return st
		}
		time.Sleep(agentcli.WaitPoll)
	}
	return ""
}

// ─── ask: hand a task to whoever is free ─────────────────────────────────

// cmdAsk gives a task to an idle agent working in the same repo (with the
// role, if --role), or starts a new one when nobody is free.
func cmdAsk(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("ask", flag.ContinueOnError)
	fs.SetOutput(stderr)
	role := fs.String("role", "", "only agents with this role (a new one gets it too)")
	agent := fs.String("agent", "", "agent command for a new agent")
	wait := fs.Bool("wait", false, "wait until it's done")
	timeout := fs.Duration("timeout", 30*time.Minute, "with --wait: give up after")
	if err := fs.Parse(args); err != nil {
		return exitcode.Usage
	}
	task := strings.Join(fs.Args(), " ")
	if task == "" {
		fmt.Fprintln(stderr, `usage: tagent ask [--role r] [--wait] "task"`)
		return exitcode.Usage
	}
	wd, _ := os.Getwd()
	root := wd
	if r, err := spawn.Git(wd, "rev-parse", "--show-toplevel"); err == nil {
		root = r
	}
	pane, name := pickIdle(tmux.QuerySessions(), root, *role)
	if pane == "" {
		base := *role
		if base == "" {
			base = "helper"
		}
		var warn string
		var err error
		name = spawn.FreeName(base)
		if pane, warn, err = spawn.Agent(spawn.Opts{Name: name, Role: *role, Agent: *agent, Cwd: wd, Wait: true}); err != nil {
			fmt.Fprintln(stderr, "ask:", err)
			return exitcode.Failure
		}
		if warn != "" {
			fmt.Fprintln(stderr, "ask:", warn)
		}
		fmt.Fprintf(stdout, "nobody free — started %s (%s)\n", name, pane)
	} else {
		fmt.Fprintf(stdout, "→ %s (%s)\n", name, pane)
	}
	tmux.TypeLine(pane, task)
	if *wait {
		return agentcli.Wait([]string{pane, "--timeout", timeout.String()}, stdout, stderr)
	}
	return exitcode.OK
}

// pickIdle finds an idle agent under root (its cwd in the repo), with role
// if given and nothing queued for it. Returns its pane and display name.
func pickIdle(sessions []tmux.SessionInfo, root, role string) (pane, name string) {
	for _, s := range sessions {
		for _, w := range s.Windows {
			for _, p := range w.Panes {
				if p.Status != tmux.StatusIdle || !(p.Path == root || strings.HasPrefix(p.Path, root+string(os.PathSeparator))) {
					continue
				}
				if role != "" && tmux.GetPaneOptionValue(p.PaneID, spawn.RoleOption) != role {
					continue
				}
				if len(queue.List(p.PaneID)) > 0 || p.PaneID == selfPane() {
					continue
				}
				name = p.Name
				if name == "" {
					name = p.PaneID
				}
				return p.PaneID, name
			}
		}
	}
	return "", ""
}
