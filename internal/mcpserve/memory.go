package mcpserve

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"tagent/internal/tasks"
)

// exitOK is the success status of a memory run; it matches the CLI's exit code.
const exitOK = 0

// Runner runs one `tagent memory` subcommand as actor and returns its exit status.
type Runner func(args []string, actor string, stdout, stderr io.Writer) int

// memSpec maps one memory_* MCP tool onto a `tagent memory` subcommand.
// Required and positional args are passed positionally; the rest as --flag=value.
type memSpec struct {
	name, desc, sub string
	required        []string
	positional      []string
	props           map[string]any
}

// MemoryTools exposes the memory graph. There is deliberately no delete tool.
func MemoryTools(run Runner) []Tool {
	scope := Str("repo (default) or shared; memory_search defaults to both")
	specs := []memSpec{
		{"memory_search", "Search the memory graph (repo and shared) for nodes matching all words.", "search",
			[]string{"query"}, []string{"query"}, map[string]any{"query": Str("Words to match"), "limit": Str("Max results, 1-50"), "scope": scope}},
		{"memory_show", "Show one memory node in full, with its broken-ref flag.", "show",
			[]string{"id"}, []string{"id"}, map[string]any{"id": Str("Node id"), "scope": scope}},
		{"memory_related", "List nodes linked to a node, breadth-first, up to depth 3.", "related",
			[]string{"id"}, []string{"id"}, map[string]any{"id": Str("Node id"), "depth": Str("1-3, default 1"), "limit": Str("Max results, default 20"), "scope": scope}},
		{"memory_add_node", "Create a memory node (text, markdown, code, json, yaml, url, file or image) that you own.", "add-node",
			[]string{"label", "kind"}, nil, map[string]any{"label": Str("Short label"), "kind": Str("Node kind"), "content": Str("Body for text kinds and url"), "ref": Str("Repo file path for file kind, or source image path"), "lang": Str("Language for code"), "tags": Str("Comma-separated tags"), "scope": scope}},
		{"memory_add_link", "Link two existing nodes with a label.", "add-link",
			[]string{"from", "to", "label"}, []string{"from", "to", "label"}, map[string]any{"from": Str("From node id"), "to": Str("To node id"), "label": Str("Link label"), "scope": scope}},
		{"memory_edit_node", "Edit a memory node you created (not one the user wrote).", "edit-node",
			[]string{"id"}, []string{"id"}, map[string]any{"id": Str("Node id"), "label": Str("New label"), "content": Str("New content"), "ref": Str("New file path"), "lang": Str("Language"), "tags": Str("Comma-separated tags"), "scope": scope}},
		{"memory_edit_link", "Relabel a link you created (not one the user wrote).", "edit-link",
			[]string{"id", "label"}, []string{"id"}, map[string]any{"id": Str("Link id"), "label": Str("New label"), "scope": scope}},
		{"memory_check", "Report corrupt records, broken file/image refs and dangling links. Changes nothing.", "check",
			nil, nil, map[string]any{"scope": scope}},
		{"memory_recall", "Recall past turns captured for this repo that match the query words. Returns JSON hits (unit_id, kind, score, text, trace_ids). Secrets are redacted at capture.", "recall",
			[]string{"query"}, []string{"query"}, map[string]any{"query": Str("Words to match"), "limit": Str("Max hits, 1-10, default 3"), "min_ratio": Str("Drop hits below this fraction of the best score, 0-1, default 0.5"), "max_chars": Str("Total text budget in characters, default 1500")}},
		{"memory_capture", "Store one turn of conversation as recall evidence for this repo. Secrets are redacted before storing. Returns the trace id.", "capture",
			[]string{"text", "source"}, nil, map[string]any{"text": Str("Turn text"), "source": Str("Where it came from, e.g. chat or tool"), "session": Str("Session id"), "role": Str("Speaker, e.g. user or assistant"), "external_id": Str("Idempotency key within the source; the same key with different text is an error")}},
	}
	var out []Tool
	for _, sp := range specs {
		sp := sp
		out = append(out, Tool{
			Name:        sp.name,
			Description: sp.desc,
			InputSchema: Schema(sp.required, sp.props),
			Run: func(wd string, a map[string]any) (string, error) {
				for _, k := range sp.required {
					if ArgStr(a, k) == "" {
						return "", fmt.Errorf("missing argument %q", k)
					}
				}
				if err := checkMemoryArgs(sp.name, a); err != nil {
					return "", err
				}
				return runMemoryMCP(sp, a, run)
			},
		})
	}
	return out
}

// checkMemoryArgs rejects recall numbers out of range before the CLI runs.
func checkMemoryArgs(name string, a map[string]any) error {
	if name != "memory_recall" {
		return nil
	}
	if s := numArg(a, "limit"); s != "" {
		if n, err := strconv.Atoi(s); err != nil || n < 1 || n > 10 {
			return fmt.Errorf("limit must be 1-10")
		}
	}
	if s := numArg(a, "min_ratio"); s != "" {
		if f, err := strconv.ParseFloat(s, 64); err != nil || f < 0 || f > 1 {
			return fmt.Errorf("min_ratio must be 0-1")
		}
	}
	if s := numArg(a, "max_chars"); s != "" {
		if n, err := strconv.Atoi(s); err != nil || n < 0 {
			return fmt.Errorf("max_chars must be a non-negative integer")
		}
	}
	return nil
}

// numArg returns an argument as text, or "" when absent or empty. Numbers
// sent unquoted are accepted too.
func numArg(a map[string]any, k string) string {
	if a[k] == nil {
		return ""
	}
	return fmt.Sprint(a[k])
}

func runMemoryMCP(sp memSpec, a map[string]any, run Runner) (string, error) {
	args := []string{sp.sub}
	posSet := map[string]bool{}
	for _, k := range sp.positional {
		posSet[k] = true
		args = append(args, ArgStr(a, k))
	}
	for k, v := range a {
		if posSet[k] || v == nil {
			continue
		}
		if s, ok := v.(string); ok && s == "" {
			continue
		}
		// MCP keys use underscores (external_id); the CLI flags use dashes.
		args = append(args, fmt.Sprintf("--%s=%v", strings.ReplaceAll(k, "_", "-"), v))
	}
	var out, errb bytes.Buffer
	code := run(args, mcpActor(), &out, &errb)
	if code != exitOK {
		msg := errb.String()
		if msg == "" {
			msg = fmt.Sprintf("memory exited %d", code)
		}
		return "", fmt.Errorf("%s", msg)
	}
	return out.String(), nil
}

// mcpActor is the caller's role. An MCP call from inside a tmux pane with no
// resolvable role is treated as an agent, so it can never act as the user.
func mcpActor() string {
	actor := tasks.CallerActor()
	if actor == "user" && os.Getenv("TMUX_PANE") != "" {
		return "agent"
	}
	return actor
}
