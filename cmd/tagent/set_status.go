package main

import (
	"os"
	"tagent/internal/exitcode"

	"tagent/internal/hook"
	"tagent/internal/tmux"
)

// cmdSetStatus implements the "set-status <status>" command: writes
// @pane_status for the current pane, read from the TMUX_PANE environment
// variable (always set when the command runs inside a tmux pane — e.g. from
// a key-binding or a script the user calls themselves).
//
// Ported from cmd_set_status in the reference Rust version (src/cli/mod.rs).
// Does not read stdin. Always returns 0 — even when arguments are missing or
// it's not running inside tmux — because this is a manually invoked command,
// not a hook: pressing the wrong key should not surface a meaningless error
// exit code.
//
// The status-writing logic (including the "clear" branch and the
// "running/idle ⇒ unset attention" rule) lives in hook.ApplyPaneStatus — the
// single source of truth, shared with the internal handlers of the hook
// package. It is not re-encoded here.
func cmdSetStatus(args []string) int {
	if len(args) == 0 {
		return exitcode.OK
	}
	status := args[0]

	pane := os.Getenv("TMUX_PANE")
	if pane == "" {
		return exitcode.OK
	}

	// `--agent NAME`: the call comes from a harness integration (e.g. the
	// Pi extension installed by `tagent install pi`) — register the
	// agent and go through the full transition (start time, unseen,
	// notifications) like the scraper does.
	if len(args) >= 3 && args[1] == "--agent" && status != "clear" {
		agent := args[2]
		tmux.SetPaneOption(pane, tmux.PaneAgent, agent)
		tmux.UnsetPaneOption(pane, tmux.PaneAgentSrc)
		// Compare with the status this integration reported last, not @pane_status: other
		// extensions may write @pane_status first, which hid running->idle (no completion notification).
		last := tmux.GetPaneOptionValue(pane, "@pane_harness_status")
		if last == "" {
			last = tmux.GetPaneOptionValue(pane, tmux.PaneStatusOpt)
		}
		tmux.SetPaneOption(pane, "@pane_harness_status", status)
		hook.Transition(pane, agent, tmux.PaneStatus(last), tmux.PaneStatus(status))
		return exitcode.OK
	}

	hook.ApplyPaneStatus(pane, status)
	return exitcode.OK
}
