// Package mcpserve is a stdio MCP server: newline-delimited JSON-RPC 2.0,
// stdlib only. The caller supplies the tools, so the protocol does not depend
// on the CLI. Each tool calls the same internal code as the CLI; nothing
// shells out.
package mcpserve

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"tagent/internal/version"
)

type Request struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

type Response struct {
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *Error          `json:"error,omitempty"`
	JSONRPC string          `json:"jsonrpc"`
}

type Error struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// Tool is one MCP tool. Run receives the working directory and the arguments.
type Tool struct {
	Name        string                                            `json:"name"`
	Description string                                            `json:"description"`
	InputSchema map[string]any                                    `json:"inputSchema"`
	Run         func(wd string, a map[string]any) (string, error) `json:"-"`
}

// Serve reads requests from in and writes one response per request to out.
func Serve(in io.Reader, out io.Writer, wd string, tools []Tool) error {
	sc := bufio.NewScanner(in)
	sc.Buffer(make([]byte, 1<<20), 64<<20)
	enc := json.NewEncoder(out)
	for sc.Scan() {
		var req Request
		if err := json.Unmarshal(sc.Bytes(), &req); err != nil {
			if err := enc.Encode(Response{JSONRPC: "2.0", ID: json.RawMessage("null"), Error: &Error{-32700, "parse error"}}); err != nil {
				return err
			}
			continue
		}
		if len(req.ID) == 0 { // notification: no response
			continue
		}
		if err := enc.Encode(Handle(wd, req, tools)); err != nil {
			return err
		}
	}
	return sc.Err()
}

// Handle answers one request.
func Handle(wd string, req Request, tools []Tool) Response {
	resp := Response{JSONRPC: "2.0", ID: req.ID}
	switch req.Method {
	case "initialize":
		var p struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(req.Params, &p)
		pv := "2025-06-18"
		if p.ProtocolVersion == "2024-11-05" || p.ProtocolVersion == "2025-03-26" || p.ProtocolVersion == "2025-06-18" {
			pv = p.ProtocolVersion
		}
		resp.Result = map[string]any{
			"protocolVersion": pv,
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]any{"name": "tagent", "version": version.Version},
		}
	case "ping":
		resp.Result = map[string]any{}
	case "tools/list":
		resp.Result = map[string]any{"tools": tools}
	case "tools/call":
		var p struct {
			Name      string         `json:"name"`
			Arguments map[string]any `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &p); err != nil {
			resp.Error = &Error{-32602, "invalid params"}
			return resp
		}
		tool, ok := findTool(tools, p.Name)
		if !ok {
			resp.Error = &Error{-32602, "unknown tool: " + p.Name}
			return resp
		}
		text, err := tool.Run(wd, p.Arguments)
		if err != nil {
			text = err.Error()
		}
		resp.Result = map[string]any{
			"content": []map[string]any{{"type": "text", "text": text}},
			"isError": err != nil,
		}
	default:
		resp.Error = &Error{-32601, "method not found: " + req.Method}
	}
	return resp
}

func findTool(tools []Tool, name string) (Tool, bool) {
	for _, t := range tools {
		if t.Name == name {
			return t, true
		}
	}
	return Tool{}, false
}

// Schema is a JSON Schema object with the given required names and properties.
func Schema(required []string, props map[string]any) map[string]any {
	if required == nil {
		required = []string{}
	}
	return map[string]any{"type": "object", "properties": props, "required": required}
}

// Str is a string property with a description.
func Str(desc string) map[string]any { return map[string]any{"type": "string", "description": desc} }

// ArgStr returns a string argument, or "" when absent or not a string.
func ArgStr(a map[string]any, k string) string {
	s, _ := a[k].(string)
	return s
}

// ArgOutputs accepts string values; numbers and booleans are stringified so a
// model that sends `"n": 3` is not rejected.
func ArgOutputs(a map[string]any) (map[string]string, error) {
	raw, ok := a["outputs"]
	if !ok || raw == nil {
		return nil, nil
	}
	m, ok := raw.(map[string]any)
	if !ok {
		return nil, errors.New("outputs must be an object of key: value")
	}
	out := make(map[string]string, len(m))
	for k, v := range m {
		if k == "" {
			return nil, errors.New("output key must not be empty")
		}
		out[k] = fmt.Sprint(v)
	}
	return out, nil
}
