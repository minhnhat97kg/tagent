package main

import (
	"fmt"
	"io"
	"os"
	"strings"
	"tagent/internal/exitcode"
	"tagent/internal/sidebar"
	"tagent/internal/tmux"
)

func cmdHandoff(args []string, stderr io.Writer) int {
	if len(args) > 1 {
		fmt.Fprintln(stderr, "usage: tagent handoff [PANE]")
		return exitcode.Usage
	}
	pane := selfPane()
	if len(args) == 1 {
		pane = tmux.ResolvePane(args[0])
	}
	if !strings.HasPrefix(pane, "%") {
		fmt.Fprintln(stderr, "handoff: specify a pane or run inside tmux")
		return exitcode.Usage
	}
	if err := sidebar.HandoffPane(pane); err != nil {
		fmt.Fprintln(stderr, err)
		return exitcode.Failure
	}
	return exitcode.OK
}

// selfPane is the pane this command runs in ($TMUX_PANE), "" outside tmux.
func selfPane() string { return os.Getenv("TMUX_PANE") }
