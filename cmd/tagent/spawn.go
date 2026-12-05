package main

import (
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"tagent/internal/agentcli"
	"tagent/internal/checkpoint"
	"tagent/internal/exitcode"
	"tagent/internal/hook"
	"tagent/internal/roster"
	"tagent/internal/spawn"
	"tagent/internal/tmux"
	"tagent/internal/workplace"
)

func agentWorktree(name string) (repo, branch, path string, err error) {
	wd, _ := os.Getwd()
	if repo, branch, path, err = workplace.Paths(wd, name); err != nil {
		return
	}
	if _, statErr := os.Stat(path); statErr != nil {
		err = fmt.Errorf("no worktree for %q at %s", name, path)
	}
	return
}

// cmdDiff shows what an agent changed in its worktree, committed or not,
// against the main checkout's HEAD.
func cmdDiff(args []string, stdout, stderr io.Writer) int {
	if len(args) < 1 {
		fmt.Fprintln(stderr, "usage: tagent diff <name> [--stat]")
		return exitcode.Usage
	}
	repo, _, path, err := agentWorktree(args[0])
	if err != nil {
		fmt.Fprintln(stderr, "diff:", err)
		return exitcode.Failure
	}
	head, _ := spawn.Git(repo, "rev-parse", "HEAD")
	spawn.Git(path, "add", "-N", ".") // show new files too
	diffArgs := append([]string{"diff", head}, args[1:]...)
	out, err := spawn.Git(path, diffArgs...)
	if err != nil {
		fmt.Fprintln(stderr, "diff:", err)
		return exitcode.Failure
	}
	fmt.Fprintln(stdout, out)
	return exitcode.OK
}

// cmdMerge commits an agent's leftover changes in its worktree and merges
// its branch into the main checkout; --discard then removes the worktree.
func cmdMerge(args []string, stdout, stderr io.Writer) int {
	if len(args) < 1 {
		fmt.Fprintln(stderr, "usage: tagent merge <name> [--discard]")
		return exitcode.Usage
	}
	name := args[0]
	repo, branch, path, err := agentWorktree(name)
	if err != nil {
		fmt.Fprintln(stderr, "merge:", err)
		return exitcode.Failure
	}
	if st, _ := spawn.Git(path, "status", "--porcelain"); st != "" {
		if _, err := spawn.Git(path, "add", "-A"); err == nil {
			spawn.Git(path, "commit", "-q", "-m", "agent "+name+": work in progress")
		}
	}
	if out, err := spawn.Git(repo, "merge", "--no-ff", "-m", "Merge "+branch, branch); err != nil {
		fmt.Fprintln(stderr, "merge:", err)
		return exitcode.Failure
	} else if out != "" {
		fmt.Fprintln(stdout, out)
	}
	fmt.Fprintf(stdout, "merged %s into %s\n", branch, repo)
	if len(args) > 1 && args[1] == "--discard" {
		return cmdDiscard([]string{name}, stdout, stderr)
	}
	return exitcode.OK
}

// cmdDiscard closes an agent's pane and deletes its worktree and branch.
func cmdDiscard(args []string, stdout, stderr io.Writer) int {
	if len(args) < 1 {
		fmt.Fprintln(stderr, "usage: tagent discard <name>")
		return exitcode.Usage
	}
	name := args[0]
	repo, branch, path, err := agentWorktree(name)
	if err != nil {
		fmt.Fprintln(stderr, "discard:", err)
		return exitcode.Failure
	}
	if pane := tmux.ResolvePane(name); pane != name {
		agentcli.Kill([]string{name}, io.Discard, io.Discard)
	}
	if _, err := spawn.Git(repo, "worktree", "remove", "--force", path); err != nil {
		fmt.Fprintln(stderr, "discard:", err)
		return exitcode.Failure
	}
	spawn.Git(repo, "branch", "-D", branch)
	fmt.Fprintf(stdout, "discarded %s (%s)\n", name, branch)
	return exitcode.OK
}

// ─── save / restore ──────────────────────────────────────────────────────

func cmdSave(stdout, stderr io.Writer) int {
	agents := roster.Collect(tmux.QuerySessions())
	if err := roster.Save(agents); err != nil {
		fmt.Fprintln(stderr, "save:", err)
		return exitcode.Failure
	}
	fmt.Fprintf(stdout, "saved %d agent(s) to %s\n", len(agents), roster.File())
	return exitcode.OK
}

// cmdRestore starts the remembered agents that aren't running — Claude
// resumes its old session.
func cmdRestore(args []string, stdout, stderr io.Writer) int {
	dry := len(args) > 0 && (args[0] == "--dry-run" || args[0] == "-n")
	snap, err := roster.Load()
	if err != nil {
		fmt.Fprintln(stderr, "restore: nothing saved yet (", roster.File(), ")")
		return exitcode.Failure
	}
	missing := roster.Missing(snap.Agents, roster.Collect(tmux.QuerySessions()))
	if len(missing) == 0 {
		fmt.Fprintf(stdout, "all %d saved agent(s) are running\n", len(snap.Agents))
		return exitcode.OK
	}
	code := exitcode.OK
	for _, a := range missing {
		label := a.Name
		if label == "" {
			label = a.Agent + " in " + a.Cwd
		}
		if dry {
			fmt.Fprintf(stdout, "would restore %s (%s %s)\n", label, a.Agent, strings.Join(roster.ResumeArgs(a), " "))
			continue
		}
		pane, _, err := spawn.Agent(spawn.Opts{Name: a.Name, Agent: a.Agent, Cwd: a.Cwd, Role: a.Role, Args: roster.ResumeArgs(a)})
		if err != nil {
			fmt.Fprintf(stderr, "restore %s: %v\n", label, err)
			code = exitcode.Failure
			continue
		}
		fmt.Fprintf(stdout, "restored %s → %s\n", label, pane)
	}
	return code
}

// ─── checkpoints / undo ──────────────────────────────────────────────────

// paneDir is where an agent works: the hook-reported cwd, else the pane's.
func paneDir(pane string) string {
	if d := tmux.GetPaneOptionValue(pane, tmux.PaneCwd); d != "" {
		return d
	}
	return tmux.DisplayMessage(pane, "#{pane_current_path}")
}

func cmdCheckpoints(args []string, stdout, stderr io.Writer) int {
	if len(args) != 1 {
		fmt.Fprintln(stderr, "usage: tagent checkpoints <agent>")
		return exitcode.Usage
	}
	pane := tmux.ResolvePane(args[0])
	dir := paneDir(pane)
	list, err := checkpoint.List(dir, hook.CheckpointKey(pane))
	if err != nil || len(list) == 0 {
		fmt.Fprintf(stdout, "no checkpoints for %s (they're taken before each turn, in a git repo)\n", args[0])
		return exitcode.OK
	}
	for i, c := range list {
		stat, _ := spawn.Git(dir, "diff", "--shortstat", c.Ref)
		if stat == "" {
			stat = "same as now"
		}
		fmt.Fprintf(stdout, "%d\t%s\t%s\n", i, c.Time.Format("15:04:05"), strings.TrimSpace(stat))
	}
	fmt.Fprintf(stdout, "\nundo the last turn: tagent undo %s · n turns back: tagent undo %s <n>\n", args[0], args[0])
	return exitcode.OK
}

// cmdUndo rolls an agent's repo back to the start of its last turn (or n
// turns earlier); --redo <ref> brings back what an undo replaced.
func cmdUndo(args []string, stdout, stderr io.Writer) int {
	if len(args) == 3 && args[1] == "--redo" {
		dir := paneDir(tmux.ResolvePane(args[0]))
		if _, err := checkpoint.Restore(dir, args[2]); err != nil {
			fmt.Fprintln(stderr, "undo --redo:", err)
			return exitcode.Failure
		}
		fmt.Fprintln(stdout, "redone")
		return exitcode.OK
	}
	if len(args) < 1 || len(args) > 2 {
		fmt.Fprintln(stderr, "usage: tagent undo <agent> [n]   |   tagent undo <agent> --redo <ref>")
		return exitcode.Usage
	}
	pane := tmux.ResolvePane(args[0])
	if st := tmux.ParsePaneStatus(tmux.GetPaneOptionValue(pane, tmux.PaneStatusOpt)); st == tmux.StatusRunning {
		fmt.Fprintf(stderr, "undo: %s is working right now — stop it first (Esc in its pane)\n", args[0])
		return exitcode.Failure
	}
	n := 0
	if len(args) == 2 {
		if v, err := strconv.Atoi(args[1]); err == nil && v >= 0 {
			n = v
		} else {
			fmt.Fprintln(stderr, "undo: n must be a number ≥ 0")
			return exitcode.Usage
		}
	}
	dir := paneDir(pane)
	list, err := checkpoint.List(dir, hook.CheckpointKey(pane))
	if err != nil || n >= len(list) {
		fmt.Fprintf(stderr, "undo: no checkpoint #%d for %s (see tagent checkpoints %s)\n", n, args[0], args[0])
		return exitcode.Failure
	}
	backup, err := checkpoint.Restore(dir, list[n].Ref)
	if err != nil {
		fmt.Fprintln(stderr, "undo:", err)
		return exitcode.Failure
	}
	fmt.Fprintf(stdout, "rolled %s back to %s (before turn #%d)\nchanged your mind? tagent undo %s --redo %s\n",
		dir, list[n].Time.Format("15:04:05"), n, args[0], backup)
	return exitcode.OK
}
