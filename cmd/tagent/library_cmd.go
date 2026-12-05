package main

import (
	"fmt"
	"io"
	"os"
	"strings"
	"tagent/internal/exitcode"

	"tagent/internal/library"
	"tagent/internal/skill"
	"tagent/internal/tasks"
)

const libraryUsage = `usage: tagent library scan
       tagent library import [--replace] [--all] [skill:NAME | mcp:NAME ...]
       tagent library init`

// cmdLibrary lists what this machine can import into the repo's library, copies
// chosen items in, and adds the suggested defaults. Nothing is written by scan.
func cmdLibrary(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, libraryUsage)
		return exitcode.Usage
	}
	wd, err := os.Getwd()
	if err != nil {
		fmt.Fprintln(stderr, "library:", err)
		return exitcode.Failure
	}
	root := tasks.MainRoot(wd)
	home, _ := os.UserHomeDir()
	switch args[0] {
	case "scan":
		return libraryScan(home, root, stdout, stderr)
	case "import":
		return libraryImport(args[1:], home, root, stdout, stderr)
	case "init":
		results, err := library.AddDefaults(root, skill.Render("tagent"))
		if err != nil {
			fmt.Fprintln(stderr, "library:", err)
			return exitcode.Failure
		}
		return printLibraryResults(results, stdout)
	}
	fmt.Fprintln(stderr, libraryUsage)
	return exitcode.Usage
}

func libraryScan(home, root string, stdout, stderr io.Writer) int {
	cands, warnings, err := library.Scan(home, root)
	if err != nil {
		fmt.Fprintln(stderr, "library:", err)
		return exitcode.Failure
	}
	for _, w := range warnings {
		fmt.Fprintln(stderr, "warning:", w)
	}
	for _, c := range cands {
		state := "new"
		switch {
		case c.Err != "":
			state = "blocked: " + c.Err
		case c.Exists:
			state = "exists"
		}
		fmt.Fprintf(stdout, "%-5s %-24s %-14s %s\n", c.Kind+":", c.Name, c.Source, state)
		if c.Note != "" {
			fmt.Fprintf(stdout, "      %s\n", c.Note)
		}
	}
	if len(cands) == 0 {
		fmt.Fprintln(stdout, "nothing to import")
	}
	return exitcode.OK
}

// libraryImport copies the named items in. --all takes every candidate that is not
// blocked. Without --replace, a name already in the library is reported and left alone.
func libraryImport(args []string, home, root string, stdout, stderr io.Writer) int {
	replace, all := false, false
	var sel []library.Selection
	for _, a := range args {
		switch {
		case a == "--replace":
			replace = true
		case a == "--all":
			all = true
		case strings.HasPrefix(a, "skill:") || strings.HasPrefix(a, "mcp:"):
			kind, name, _ := strings.Cut(a, ":")
			sel = append(sel, library.Selection{Kind: kind, Name: name})
		default:
			fmt.Fprintln(stderr, libraryUsage)
			return exitcode.Usage
		}
	}
	if all {
		cands, _, err := library.Scan(home, root)
		if err != nil {
			fmt.Fprintln(stderr, "library:", err)
			return exitcode.Failure
		}
		for _, c := range cands {
			if c.Err == "" {
				sel = append(sel, library.Selection{Kind: c.Kind, Name: c.Name})
			}
		}
	}
	if len(sel) == 0 {
		fmt.Fprintln(stderr, libraryUsage)
		return exitcode.Usage
	}
	results, err := library.Import(home, root, sel, replace)
	if err != nil {
		fmt.Fprintln(stderr, "library:", err)
		return exitcode.Failure
	}
	return printLibraryResults(results, stdout)
}

// printLibraryResults prints one line per item and fails when any item errored.
func printLibraryResults(results []library.Result, stdout io.Writer) int {
	code, mcp := exitcode.OK, false
	for _, r := range results {
		line := fmt.Sprintf("%s %s:%s", r.Status, r.Kind, r.Name)
		if r.Error != "" {
			line += ": " + r.Error
		}
		fmt.Fprintln(stdout, line)
		if r.Note != "" {
			fmt.Fprintf(stdout, "  %s\n", r.Note)
		}
		if r.Status == "error" {
			code = exitcode.Failure
		}
		mcp = mcp || (r.Kind == "mcp" && (r.Status == "imported" || r.Status == "replaced"))
	}
	if mcp {
		fmt.Fprintln(stdout, "MCP servers stay unapproved until you approve them in Settings > MCP.")
	}
	return code
}
