package main

// `tagent mcp`: a stdio MCP server with typed ticket and pane tools for harnesses
// and small models. The protocol and the skill and memory tools live in
// internal/mcpserve; the ticket and pane tools stay here until pane.go moves. Nothing shells out.

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"tagent/internal/exitcode"
	"tagent/internal/taskcli"

	"tagent/internal/mcpserve"
	"tagent/internal/tasks"
)

func cmdMCP(stdout, stderr io.Writer) int {
	wd, _ := os.Getwd()
	if err := mcpserve.Serve(os.Stdin, stdout, wd, mcpTools()); err != nil {
		fmt.Fprintln(stderr, "mcp:", err)
		return exitcode.Failure
	}
	return exitcode.OK
}

func mcpTools() []mcpserve.Tool {
	return append(append(taskMCPTools(), mcpserve.MemoryTools(runMemory)...), mcpserve.SkillTools()...)
}

func taskMCPTools() []mcpserve.Tool {
	return []mcpserve.Tool{
		{
			Name:        "task_show",
			Description: "Show a ticket: its status, description, comments and handoffs.",
			InputSchema: mcpserve.Schema([]string{"id"}, map[string]any{"id": mcpserve.Str("Ticket id, e.g. 12")}),
			Run: func(wd string, a map[string]any) (string, error) {
				scope := tasks.Scope(wd)
				t, err := tasks.Get(scope, mcpserve.ArgStr(a, "id"))
				if err != nil {
					return "", err
				}
				return taskcli.BriefView(scope, t)
			},
		},
		{
			Name:        "task_move",
			Description: "Finish your step: move the ticket to a next status with a short handoff and optional outputs.",
			InputSchema: mcpserve.Schema([]string{"id", "to"}, map[string]any{
				"id":      mcpserve.Str("Ticket id"),
				"to":      mcpserve.Str("Next status, one of the Allowed next statuses in your prompt (or 'blocked')"),
				"comment": mcpserve.Str("Short handoff: checks run, changed paths, next step"),
				"outputs": map[string]any{"type": "object", "description": "Requested outputs as key:value strings", "additionalProperties": map[string]any{"type": "string"}},
			}),
			Run: func(wd string, a map[string]any) (string, error) {
				scope := tasks.Scope(wd)
				id, to := mcpserve.ArgStr(a, "id"), mcpserve.ArgStr(a, "to")
				outputs, err := mcpserve.ArgOutputs(a)
				if err != nil {
					return "", err
				}
				if err := tasks.Move(scope, id, to, mcpserve.ArgStr(a, "comment"), tasks.MutationOptions{Outputs: outputs}); err != nil {
					return "", err
				}
				if err := taskcli.DispatchEntry(wd, scope, id, to); err != nil {
					return "", err
				}
				return fmt.Sprintf("Ticket %s moved to %s.", id, to), nil
			},
		},
		{
			Name:        "task_comment",
			Description: "Add a comment to a ticket. Use @role to notify another role.",
			InputSchema: mcpserve.Schema([]string{"id", "text"}, map[string]any{
				"id":   mcpserve.Str("Ticket id"),
				"text": mcpserve.Str("Comment text"),
			}),
			Run: func(wd string, a map[string]any) (string, error) {
				err := tasks.Comment(tasks.Scope(wd), mcpserve.ArgStr(a, "id"), tasks.CallerActor(), mcpserve.ArgStr(a, "text"), nil)
				var notice *tasks.CommentNotice
				if errors.As(err, &notice) {
					return "Comment saved. " + notice.Error(), nil
				}
				if err != nil {
					return "", err
				}
				return "Comment added.", nil
			},
		},
		{
			Name:        "task_add",
			Description: "Create a new ticket in todo. Returns its id.",
			InputSchema: mcpserve.Schema([]string{"title"}, map[string]any{
				"title":       mcpserve.Str("Short summary, under 80 characters"),
				"description": mcpserve.Str("Ticket spec: ## Requirement, ## Acceptance criteria (- [ ] items), ## Out of scope"),
				"to":          mcpserve.Str("Comma-separated role names to assign"),
				"priority":    map[string]any{"type": "string", "enum": []string{"high", "normal", "low"}, "description": "Default normal"},
				"workflow":    mcpserve.Str("Workflow name to attach; omit for default_workflow"),
			}),
			Run: func(wd string, a map[string]any) (string, error) {
				var names []string
				if to := mcpserve.ArgStr(a, "to"); to != "" {
					names = strings.Split(to, ",")
				}
				opt := tasks.MutationOptions{Actor: tasks.CallerActor(), Workflow: mcpserve.ArgStr(a, "workflow"), Priority: mcpserve.ArgStr(a, "priority")}
				text := strings.TrimSpace(mcpserve.ArgStr(a, "title"))
				if d := strings.TrimSpace(mcpserve.ArgStr(a, "description")); d != "" {
					text += "\n\n" + d
				}
				t, err := tasks.Add(tasks.Scope(wd), text, names, opt)
				if err != nil {
					return "", err
				}
				return t.ID, nil
			},
		},
		{
			Name:        "pane_add",
			Description: "Add or update a web pane (one HTML file) the user can put in the web UI layout. It is read-only (GET) until the user allows actions; you can only change a pane you created.",
			InputSchema: mcpserve.Schema([]string{"name", "html"}, map[string]any{
				"name": mcpserve.Str("Letters, digits, - and _, up to 64"),
				"html": mcpserve.Str("A complete HTML document; it may load /ext/sdk.js and call tagent.api(path)"),
			}),
			Run: func(wd string, a map[string]any) (string, error) {
				return paneAdd(mcpserve.ArgStr(a, "name"), mcpserve.ArgStr(a, "html"))
			},
		},
		{
			Name:        "pane_list",
			Description: "List the web panes: name and who made it (user, or agent with its access).",
			InputSchema: mcpserve.Schema([]string{}, map[string]any{}),
			Run:         func(wd string, a map[string]any) (string, error) { return paneList(), nil },
		},
	}
}
