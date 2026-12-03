package configui

import (
	"fmt"
	"io"
	"strings"
	"tagent/internal/config"
	"text/tabwriter"
)

// Dispatch implements `tagent config [list | get <key> | set <key>
// <value> | reset <key> | path]`; no arguments opens the settings screen; `board` opens its Board tab.
func Dispatch(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		return RunUI(tabGeneral)
	}
	switch args[0] {
	case "board":
		return RunUI(tabBoard)
	case "list":
		w := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
		fmt.Fprintln(w, "KEY\tVALUE\tDEFAULT\tGROUP")
		for _, s := range config.All() {
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", s.Key, config.Display(config.Get(s)), config.Display(s.Default), s.Group)
		}
		w.Flush()
		return 0
	case "path":
		fmt.Fprintln(stdout, config.ConfigFile())
		return 0
	case "get", "set", "reset":
		if len(args) < 2 {
			break
		}
		s, ok := config.Find(args[1])
		if !ok {
			fmt.Fprintf(stderr, "config: unknown setting %q (see `tagent config list`)\n", args[1])
			return 2
		}
		switch args[0] {
		case "get":
			fmt.Fprintln(stdout, config.Get(s))
		case "reset":
			old := config.Get(s)
			if err := config.Reset(s); err != nil {
				fmt.Fprintln(stderr, "config:", err)
				return 1
			}
			if s.Reload {
				config.ReloadKeys(old)
			}
		case "set":
			if len(args) < 3 {
				break
			}
			old := config.Get(s)
			v, err := config.Set(s, strings.Join(args[2:], " "))
			if err != nil {
				fmt.Fprintln(stderr, "config:", err)
				return 2
			}
			if s.Reload {
				config.ReloadKeys(old)
			}
			fmt.Fprintf(stdout, "%s = %s\n", s.Key, config.Display(v))
		}
		return 0
	}
	fmt.Fprintln(stderr, "usage: tagent config [list | get <key> | set <key> <value> | reset <key> | path]")
	return 2
}
