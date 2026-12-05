package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"tagent/internal/exitcode"
	"time"

	"tagent/internal/memgraph"
	"tagent/internal/tasks"
	"tagent/internal/ummem"
)

const memoryUsage = `usage: tagent memory <search|show|related|add-node|add-link|edit-node|edit-link|rm-node|rm-link|check|recall|capture|forget> [args] [--scope repo|shared]
  search <words...> [--limit N]      (default scope: repo and shared)
  show <id>
  related <id> [--depth 1-3] [--limit N]
  add-node --label L --kind text|markdown|code|json|yaml|url|file|image [--content C | --ref PATH] [--lang L] [--tags a,b]
  add-link <from> <to> <label>
  edit-node <id> [--label L] [--content C] [--ref R] [--lang L] [--tags a,b]
  edit-link <id> --label L
  rm-node <id> | rm-link <id>        (user only)
  check
  recall <words...> [--limit N=3] [--min-ratio F=0.5] [--max-chars N=1500] [--since 72h|7d|2026-11-01]
                                     past captured turns of this repo, JSON hits
  capture --source S [--session ID] [--role R] [--external-id ID] [--text T]
                                     store one turn (reads stdin without --text); prints its trace id
  forget <trace-id>                  (user only) delete one captured turn`

// ummemProject is the ProjectID for the repo's recall store. Each repo has its
// own database, so one fixed id is enough and survives a repo being moved.
const ummemProject = "repo"

// memoryIn is where capture reads turn text when --text is absent. Tests replace it.
var memoryIn io.Reader = os.Stdin

// recallHit is one recall result as printed by `tagent memory recall`.
type recallHit struct {
	UnitID   int64   `json:"unit_id"`
	Kind     string  `json:"kind"`
	Score    float64 `json:"score"`
	Text     string  `json:"text"`
	TraceIDs []int64 `json:"trace_ids"`
}

// openRecall opens <main root>/.tasks/ummem.db. With create false a missing
// database returns (nil, nil), so reads never create one.
func openRecall(wd string, create bool) (*ummem.Store, error) {
	path := filepath.Join(tasks.MainRoot(wd), ".tasks", "ummem.db")
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) && !create {
		return nil, nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	return ummem.Open(context.Background(), path, ummem.Options{})
}

// parseSince reads --since as a duration back from now (Go syntax, or Nd for
// days) or as a calendar date. Empty means no lower bound.
func parseSince(s string, now time.Time) (time.Time, error) {
	if s == "" {
		return time.Time{}, nil
	}
	if days, ok := strings.CutSuffix(s, "d"); ok {
		if n, err := strconv.Atoi(days); err == nil && n >= 0 {
			return now.AddDate(0, 0, -n), nil
		}
	}
	if d, err := time.ParseDuration(s); err == nil && d >= 0 {
		return now.Add(-d), nil
	}
	if t, err := time.ParseInLocation("2006-01-02", s, now.Location()); err == nil {
		return t, nil
	}
	return time.Time{}, fmt.Errorf("--since wants a duration (72h, 7d) or a date (2026-11-01), got %q", s)
}

// cmdMemory is the agent/user entry point to the memory graph. Reads print JSON.
func cmdMemory(args []string, stdout, stderr io.Writer) int {
	return runMemory(args, tasks.CallerActor(), stdout, stderr)
}

// runMemory runs one memory subcommand as actor.
func runMemory(args []string, actor string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, memoryUsage)
		return exitcode.Usage
	}
	sub, rest := args[0], args[1:]
	fs := flag.NewFlagSet("memory "+sub, flag.ContinueOnError)
	fs.SetOutput(stderr)
	scope := fs.String("scope", "", "repo or shared (search: both)")
	limit := fs.Int("limit", 0, "max results")
	depth := fs.Int("depth", 1, "link depth 1-3")
	label := fs.String("label", "", "label")
	kind := fs.String("kind", "", "node kind")
	lang := fs.String("lang", "", "code language")
	content := fs.String("content", "", "content")
	ref := fs.String("ref", "", "file path or image source")
	tags := fs.String("tags", "", "comma-separated tags")
	text := fs.String("text", "", "capture: turn text (omit to read stdin)")
	source := fs.String("source", "", "capture: where the turn came from, e.g. chat or tool")
	session := fs.String("session", "", "capture: session id")
	role := fs.String("role", "", "capture: speaker, e.g. user or assistant")
	externalID := fs.String("external-id", "", "capture: idempotency key within the source")
	minRatio := fs.Float64("min-ratio", 0.5, "recall: drop hits below this fraction of the best score")
	maxChars := fs.Int("max-chars", 1500, "recall: total text budget in characters")
	since := fs.String("since", "", "recall: only turns newer than this (duration or date)")

	// Accept flags before or after positional arguments.
	var pos []string
	for {
		if err := fs.Parse(rest); err != nil {
			return exitcode.Usage
		}
		if fs.NArg() == 0 {
			break
		}
		pos = append(pos, fs.Arg(0))
		rest = fs.Args()[1:]
	}

	if *scope != "" && *scope != memgraph.ScopeRepo && *scope != memgraph.ScopeShared {
		fmt.Fprintln(stderr, "memory: --scope must be repo or shared")
		return exitcode.Usage
	}
	wd, _ := os.Getwd()
	open := func(s string) (*memgraph.Graph, error) {
		if s == "" {
			s = memgraph.ScopeRepo
		}
		return memgraph.Open(s, tasks.MainRoot(wd))
	}
	var set = map[string]bool{}
	fs.Visit(func(f *flag.Flag) { set[f.Name] = true })
	fail := func(err error) int {
		fmt.Fprintln(stderr, "memory:", err)
		return exitcode.Failure
	}
	need := func(n int) bool {
		if len(pos) < n {
			fmt.Fprintln(stderr, memoryUsage)
			return false
		}
		return true
	}

	switch sub {
	case "search":
		if len(pos) == 0 {
			fmt.Fprintln(stderr, memoryUsage)
			return exitcode.Usage
		}
		scopes := []string{memgraph.ScopeRepo, memgraph.ScopeShared}
		if *scope != "" {
			scopes = []string{*scope}
		}
		var hits []memgraph.Hit
		for _, s := range scopes {
			g, err := open(s)
			if err != nil {
				return fail(err)
			}
			h, err := g.Search(strings.Join(pos, " "), *limit)
			if err != nil {
				return fail(err)
			}
			hits = append(hits, h...)
		}
		if *limit > 0 && len(hits) > *limit {
			hits = hits[:*limit]
		}
		return memJSON(stdout, hits)
	case "show":
		if !need(1) {
			return exitcode.Usage
		}
		g, err := open(*scope)
		if err != nil {
			return fail(err)
		}
		h, err := g.Get(pos[0])
		if err != nil {
			return fail(err)
		}
		return memJSON(stdout, h)
	case "related":
		if !need(1) {
			return exitcode.Usage
		}
		g, err := open(*scope)
		if err != nil {
			return fail(err)
		}
		steps, err := g.Related(pos[0], *depth, *limit)
		if err != nil {
			return fail(err)
		}
		return memJSON(stdout, steps)
	case "add-node":
		g, err := open(*scope)
		if err != nil {
			return fail(err)
		}
		n := memgraph.Node{Label: *label, Kind: *kind, Lang: *lang, Content: *content, Ref: *ref, Tags: splitTags(*tags)}
		out, err := g.AddNode(actor, n)
		if err != nil {
			return fail(err)
		}
		return memJSON(stdout, out)
	case "add-link":
		if !need(3) {
			return exitcode.Usage
		}
		g, err := open(*scope)
		if err != nil {
			return fail(err)
		}
		out, err := g.AddLink(actor, pos[0], pos[1], pos[2])
		if err != nil {
			return fail(err)
		}
		return memJSON(stdout, out)
	case "edit-node":
		if !need(1) {
			return exitcode.Usage
		}
		g, err := open(*scope)
		if err != nil {
			return fail(err)
		}
		var p memgraph.NodePatch
		if set["label"] {
			p.Label = label
		}
		if set["content"] {
			p.Content = content
		}
		if set["ref"] {
			p.Ref = ref
		}
		if set["lang"] {
			p.Lang = lang
		}
		if set["tags"] {
			t := splitTags(*tags)
			p.Tags = &t
		}
		out, err := g.EditNode(actor, pos[0], p)
		if err != nil {
			return fail(err)
		}
		return memJSON(stdout, out)
	case "edit-link":
		if !need(1) {
			return exitcode.Usage
		}
		g, err := open(*scope)
		if err != nil {
			return fail(err)
		}
		out, err := g.EditLink(actor, pos[0], *label)
		if err != nil {
			return fail(err)
		}
		return memJSON(stdout, out)
	case "rm-node", "rm-link":
		if !need(1) {
			return exitcode.Usage
		}
		g, err := open(*scope)
		if err != nil {
			return fail(err)
		}
		if sub == "rm-node" {
			err = g.DeleteNode(actor, pos[0])
		} else {
			err = g.DeleteLink(actor, pos[0])
		}
		if err != nil {
			return fail(err)
		}
		fmt.Fprintln(stdout, "deleted", pos[0])
		return exitcode.OK
	case "check":
		scopes := []string{memgraph.ScopeRepo, memgraph.ScopeShared}
		if *scope != "" {
			scopes = []string{*scope}
		}
		var reps []memgraph.Report
		for _, s := range scopes {
			g, err := open(s)
			if err != nil {
				return fail(err)
			}
			r, err := g.Check()
			if err != nil {
				return fail(err)
			}
			reps = append(reps, r)
		}
		return memJSON(stdout, reps)
	case "recall":
		if strings.TrimSpace(strings.Join(pos, " ")) == "" {
			fmt.Fprintln(stderr, memoryUsage)
			return exitcode.Usage
		}
		n := *limit
		if n == 0 {
			n = 3
		}
		if n < 0 || *minRatio < 0 || *minRatio > 1 || *maxChars < 0 {
			fmt.Fprintln(stderr, "memory: --limit must be positive, --min-ratio 0-1, --max-chars not negative")
			return exitcode.Usage
		}
		sinceT, err := parseSince(*since, time.Now())
		if err != nil {
			fmt.Fprintln(stderr, "memory:", err)
			return exitcode.Usage
		}
		st, err := openRecall(wd, false)
		if err != nil {
			return fail(err)
		}
		out := []recallHit{}
		if st != nil {
			defer st.Close()
			hits, err := st.Search(context.Background(), ummem.Query{
				Text:          strings.Join(pos, " "),
				ProjectID:     ummemProject,
				Since:         sinceT,
				Limit:         n,
				MinScoreRatio: *minRatio,
				MaxChars:      *maxChars,
			})
			if err != nil {
				return fail(err)
			}
			for _, h := range hits {
				out = append(out, recallHit{UnitID: h.UnitID, Kind: h.Kind, Score: h.Score, Text: h.Text, TraceIDs: h.TraceIDs})
			}
		}
		return memJSON(stdout, out)
	case "capture":
		if *source == "" {
			fmt.Fprintln(stderr, "memory: capture needs --source")
			return exitcode.Usage
		}
		body := *text
		if !set["text"] {
			b, err := io.ReadAll(memoryIn)
			if err != nil {
				return fail(err)
			}
			body = string(b)
		}
		st, err := openRecall(wd, true)
		if err != nil {
			return fail(err)
		}
		defer st.Close()
		id, err := st.Capture(context.Background(), ummem.CaptureInput{
			ProjectID:  ummemProject,
			Source:     *source,
			SessionID:  *session,
			Role:       *role,
			ExternalID: *externalID,
			Text:       body,
		})
		switch {
		case errors.Is(err, ummem.ErrInvalid):
			fmt.Fprintln(stderr, "memory:", err)
			return exitcode.Usage
		case errors.Is(err, ummem.ErrConflict), errors.Is(err, ummem.ErrTombstoned):
			fmt.Fprintln(stderr, "memory:", err)
			return exitcode.Failure
		case err != nil:
			return fail(err)
		}
		fmt.Fprintln(stdout, id)
		return exitcode.OK
	case "forget":
		if actor != "user" {
			fmt.Fprintf(stderr, "memory: %s cannot forget; only the user can\n", actor)
			return exitcode.Failure
		}
		if !need(1) {
			return exitcode.Usage
		}
		id, err := strconv.ParseInt(pos[0], 10, 64)
		if err != nil {
			fmt.Fprintln(stderr, "memory: trace id must be a number")
			return exitcode.Usage
		}
		st, err := openRecall(wd, false)
		if err != nil {
			return fail(err)
		}
		if st == nil {
			fmt.Fprintf(stderr, "memory: trace %d not found\n", id)
			return exitcode.Failure
		}
		defer st.Close()
		if err := st.Tombstone(context.Background(), id); err != nil {
			if errors.Is(err, ummem.ErrNotFound) {
				fmt.Fprintf(stderr, "memory: trace %d not found\n", id)
				return exitcode.Failure
			}
			return fail(err)
		}
		fmt.Fprintln(stdout, "forgot", id)
		return exitcode.OK
	}
	fmt.Fprintln(stderr, memoryUsage)
	return exitcode.Usage
}

func splitTags(s string) []string {
	var out []string
	for _, t := range strings.Split(s, ",") {
		if t = strings.TrimSpace(t); t != "" {
			out = append(out, t)
		}
	}
	return out
}

func memJSON(w io.Writer, v any) int {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return exitcode.Failure
	}
	return exitcode.OK
}
