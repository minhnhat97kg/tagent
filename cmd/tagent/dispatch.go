package main

import (
	"fmt"
	"io"
	"os"
	"slices"
	"tagent/internal/configui"

	"tagent/internal/board"
	"tagent/internal/config"
	"tagent/internal/hook"
	"tagent/internal/install"
	"tagent/internal/roles"
	"tagent/internal/scrape"
	"tagent/internal/setup"
	"tagent/internal/sidebar"
	"tagent/internal/tmux"
	"tagent/internal/version"
	"tagent/internal/watch"
	"tagent/internal/worktree"
)

// cwdIsWorkspace: a bare tagent adds its folder unless it runs in an auto sidebar pane.
func cwdIsWorkspace(paneRole string) bool { return paneRole != "sidebar" }

// Exit codes, following the sysexits convention:
//
//	0   success
//	1   runtime failure (tmux error, pane gone, agent waiting)
//	2   argument error
//	124 wait timed out (timeout(1) convention)
//	70  EX_SOFTWARE — known command but not yet implemented
//	127 command does not exist
const (
	exitOK             = 0
	exitFailure        = 1
	exitUsage          = 2
	exitNotImplemented = 70
	exitUnknownCommand = 127
)

// notImplemented lists commands that will be added later. Remove entries as
// they get implemented; TestStubCommandsExit70 keeps this list from being
// forgotten.
var notImplemented = map[string]string{
	"capture": "phase 5",
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		// No subcommand means run the sidebar TUI. Print nothing to
		// stdout/stderr on this path — sidebar.Run() owns the entire screen.
		// Its folder becomes a workspace, except in auto sidebars (the scraper starts those anywhere).
		if wd, _ := os.Getwd(); cwdIsWorkspace(tmux.GetPaneOptionValue(os.Getenv("TMUX_PANE"), tmux.PaneRole)) {
			board.AddWorkspace(wd)
		}
		return sidebar.RunSharedRelay()
	}

	cmd := args[0]
	rest := args[1:]
	switch cmd {
	case "sidebar":
		return sidebar.RunSharedRelay() // hidden: the auto sidebar pane
	case "sidebar-server":
		return sidebar.SharedServer()
	case "help", "--help", "-h":
		return cmdHelp(stdout)
	case "version", "--version":
		fmt.Fprintln(stdout, version.Version)
		return exitOK
	case "set-status":
		return cmdSetStatus(rest)
	case "toggle":
		return sidebar.Toggle(rest)
	case "toggle-all":
		return sidebar.ToggleAll(rest)
	case "auto-close":
		return sidebar.AutoClose(rest)
	case "hook":
		// Pure wiring: hook.Dispatch (the "handlers" task) reads TMUX_PANE
		// itself, reads/parses the JSON on stdin via the adapter itself, and
		// decides on its own whether to print Response to stdout (only Stop
		// prints — see the doc comment on event.Event.Response). No router
		// logic lives here.
		return hook.Dispatch(rest, os.Stdin, stdout)
	case "setup":
		// Pure wiring: setup.Dispatch generates config from the adapter
		// registry itself and reports errors/warnings to stderr itself —
		// this is a user-initiated action, not a hook, so it does not follow
		// the hook's silent soft-degradation philosophy.
		return setup.Dispatch(rest, stdout, stderr)
	case "list":
		return cmdList(rest, stdout)
	case "new":
		return cmdNew(rest, stdout, stderr)
	case "handoff":
		return cmdHandoff(rest, stderr)
	case "name":
		return cmdName(rest, stderr)
	case "ctx":
		return cmdCtx(rest, stdout, stderr)
	case "workflow":
		return cmdWorkflow(args[1:], stdout, stderr)
	case "board":
		return cmdBoard(rest, stdout, stderr)
	case "schedule":
		return cmdSchedule(rest, stdout, stderr)
	case "workplace":
		return cmdWorkplace(rest, stdout, stderr)
	case "task":
		return cmdTask(rest, stdout, stderr)
	case "mcp":
		return cmdMCP(stdout, stderr)
	case "library":
		return cmdLibrary(rest, stdout, stderr)
	case "skill":
		return cmdSkill(rest, stdout, stderr)
	case "memory":
		return cmdMemory(rest, stdout, stderr)
	case "pane":
		return cmdPane(rest, stdout, stderr)
	case "sessions":
		return cmdSessions(rest, stdout, stderr)
	case "web":
		return cmdWeb(rest, stdout, stderr)
	case "stats":
		return cmdStats(rest, stdout, stderr)
	case "watch":
		return sidebar.Run()
	case "digest":
		return sidebar.Digest(rest, stdout, stderr)
	case "events":
		return watch.Stream(rest, stdout)
	case "read":
		return cmdRead(rest, stdout, stderr)
	case "report":
		return cmdReport(rest, stdout, stderr)
	case "send":
		return cmdSend(rest, stdout, stderr)
	case "chat":
		return cmdChat(rest, stdout, stderr)
	case "config":
		return configui.Dispatch(rest, stdout, stderr)
	case "roles", "agents":
		if cmd == "agents" && len(rest) > 0 && rest[0] == "migrate" {
			return cmdAgentsMigrate(rest[1:], stdout, stderr)
		}
		wd, _ := os.Getwd()
		if len(rest) > 0 { // roles <name>: print its prompt
			def, ok := roles.GetIn(wd, rest[0])
			if !ok {
				fmt.Fprintf(stderr, "agents: no agent %q (have: %v)\n", rest[0], roles.NamesIn(wd))
				return exitFailure
			}
			fmt.Fprintln(stdout, def.Instructions)
			return exitOK
		}
		for _, n := range roles.NamesIn(wd) {
			fmt.Fprintln(stdout, n)
		}
		return exitOK
	case "checkpoints":
		return cmdCheckpoints(rest, stdout, stderr)
	case "undo":
		return cmdUndo(rest, stdout, stderr)
	case "ask":
		return cmdAsk(rest, stdout, stderr)
	case "queue":
		return cmdQueue(rest, stdout, stderr)
	case "tokens":
		return cmdTokens(stdout)
	case "save":
		return cmdSave(stdout, stderr)
	case "restore":
		return cmdRestore(rest, stdout, stderr)
	case "fanout":
		return cmdFanout(rest, stdout, stderr)
	case "compare":
		return cmdCompare(rest, stdout, stderr)
	case "diff":
		return cmdDiff(rest, stdout, stderr)
	case "merge":
		return cmdMerge(rest, stdout, stderr)
	case "discard":
		return cmdDiscard(rest, stdout, stderr)
	case "answer":
		return cmdAnswer(rest, stdout, stderr)
	case "next":
		return cmdNext(stdout)
	case "kill":
		return cmdKill(rest, stdout, stderr)
	case "reload":
		return cmdReload(stdout)
	case "explain":
		if len(rest) != 1 {
			fmt.Fprintln(stderr, "usage: tagent explain <pane|name>")
			return exitUsage
		}
		fmt.Fprint(stdout, scrape.Explain(tmux.ResolvePane(rest[0])))
		return exitOK
	case "wait":
		return cmdWait(rest, stdout, stderr)
	case "install":
		if !slices.Contains(rest, "--list") && !slices.Contains(rest, "--dry-run") {
			if seeded, err := config.Seed(); err != nil {
				fmt.Fprintln(stderr, "tagent: could not write", config.ConfigFile()+":", err)
			} else if seeded {
				fmt.Fprintln(stdout, "config  "+config.ConfigFile()+" (defaults)")
			}
		}
		return install.Dispatch(false, rest, stdout, stderr)
	case "uninstall":
		return install.Dispatch(true, rest, stdout, stderr)
	case "scrape":
		// The scraper starts with tmux, so it also runs board triggers and the web UI.
		go runBackground()
		return scrape.Run()
	case "spawn":
		// Pure wiring: worktree.Dispatch creates the git worktree + tmux
		// window + runs the agent itself, and reports clear errors to
		// stderr itself (a user-initiated action, not a silent
		// soft-degradation).
		return worktree.Dispatch(rest, stdout, stderr)
	}

	if phase, ok := notImplemented[cmd]; ok {
		fmt.Fprintf(stderr, "tagent: %s not implemented (%s)\n", cmd, phase)
		return exitNotImplemented
	}

	fmt.Fprintf(stderr, "tagent: unknown command %q\n", cmd)
	return exitUnknownCommand
}
