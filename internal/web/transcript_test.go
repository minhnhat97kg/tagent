package web

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"tagent/internal/queue"
	"tagent/internal/tmux"
)

func TestTranscriptAPI(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	path := filepath.Join(home, ".claude", "projects", "p", "s1.jsonl")
	os.MkdirAll(filepath.Dir(path), 0700)
	os.WriteFile(path, []byte(`{"type":"user","uuid":"u","message":{"role":"user","content":"ask"}}`+"\n"+
		`{"type":"assistant","uuid":"a","parentUuid":"u","message":{"role":"assistant","content":[{"type":"tool_use","id":"t1","name":"Bash","input":{"command":"go test ./..."}}]}}`+"\n"), 0600)
	fake := tmux.NewFake()
	fake.Set("claude", "show", "-t", "%3", "-pv", tmux.PaneAgent)
	fake.Set("s1", "show", "-t", "%3", "-pv", tmux.PaneSessionID)
	fake.Set("running", "show", "-t", "%3", "-pv", tmux.PaneStatusOpt)
	defer tmux.SetRunner(fake)()
	s := &server{token: "secret", dir: t.TempDir()}

	// The pane id is path-escaped by the browser (%3 -> %253).
	w := request(s, "GET", "/api/agents/%253/transcript", "", true)
	var got struct {
		Items  []struct{ Role, Text string }
		Cursor string
		Status string
		Reset  bool
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err, w.Body.String())
	}
	if len(got.Items) != 2 || got.Items[0].Text != "ask" || got.Status != "running" {
		t.Fatalf("%s", w.Body)
	}
	// Incremental: nothing after the cursor.
	w = request(s, "GET", "/api/agents/%253/transcript?after="+got.Cursor, "", true)
	if !strings.Contains(w.Body.String(), `"items":[]`) {
		t.Fatal(w.Body.String())
	}

	// Waiting agent: the message is queued, not typed.
	fake.Set("waiting", "show", "-t", "%3", "-pv", tmux.PaneStatusOpt)
	w = request(s, "POST", "/api/pane/send", `{"pane":"%3","data":"next step"}`, true)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"queued":true`) || len(queue.List("%3")) != 1 {
		t.Fatalf("send while waiting: %d %s", w.Code, w.Body)
	}
}

// Claude Code wraps long pasted input; Chat shows the inner text only.
func TestTranscriptStripsPastedContentWrapper(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	path := filepath.Join(home, ".claude", "projects", "p", "s1.jsonl")
	os.MkdirAll(filepath.Dir(path), 0700)
	os.WriteFile(path, []byte(`{"type":"user","uuid":"u","message":{"role":"user","content":"<pasted_content id=\"7090\">\nline one\nline two\n</pasted_content id=\"7090\">"}}`+"\n"+
		`{"type":"user","uuid":"p","parentUuid":"u","message":{"role":"user","content":"plain ask"}}`+"\n"+
		`{"type":"user","uuid":"m","parentUuid":"p","message":{"role":"user","content":"<pasted_content id=\"8\">\nfoo\n</pasted_content id=\"8\"> please fix"}}`+"\n"+
		`{"type":"user","uuid":"b","parentUuid":"m","message":{"role":"user","content":"<\\pasted_content id=\"9\">\nbar\n<\\/pasted_content>"}}`+"\n"), 0600)
	fake := tmux.NewFake()
	fake.Set("claude", "show", "-t", "%3", "-pv", tmux.PaneAgent)
	fake.Set("s1", "show", "-t", "%3", "-pv", tmux.PaneSessionID)
	fake.Set("running", "show", "-t", "%3", "-pv", tmux.PaneStatusOpt)
	defer tmux.SetRunner(fake)()
	s := &server{token: "secret", dir: t.TempDir()}

	w := request(s, "GET", "/api/agents/%253/transcript", "", true)
	var got struct {
		Items []struct{ Role, Text string }
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err, w.Body.String())
	}
	if len(got.Items) != 4 || got.Items[0].Text != "line one\nline two" || got.Items[1].Text != "plain ask" || got.Items[2].Text != "foo\n please fix" || got.Items[3].Text != "bar" {
		t.Fatalf("%s", w.Body)
	}
}

func TestTranscriptContextField(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	path := filepath.Join(home, ".claude", "projects", "p", "s1.jsonl")
	os.MkdirAll(filepath.Dir(path), 0700)
	os.WriteFile(path, []byte(`{"type":"user","uuid":"u","message":{"role":"user","content":"ask"}}`+"\n"+
		`{"type":"assistant","uuid":"a","parentUuid":"u","message":{"id":"m1","model":"claude-sonnet-5-5","content":[{"type":"text","text":"hi"}],"usage":{"input_tokens":400,"output_tokens":9,"cache_read_input_tokens":40000,"cache_creation_input_tokens":5000}}}`+"\n"), 0600)
	fake := tmux.NewFake()
	fake.Set("claude", "show", "-t", "%3", "-pv", tmux.PaneAgent)
	fake.Set("s1", "show", "-t", "%3", "-pv", tmux.PaneSessionID)
	fake.Set("idle", "show", "-t", "%3", "-pv", tmux.PaneStatusOpt)
	defer tmux.SetRunner(fake)()
	s := &server{token: "secret", dir: t.TempDir()}

	w := request(s, "GET", "/api/agents/%253/transcript", "", true)
	var got struct {
		Context *struct {
			Used    int64
			Window  int64
			Percent int
		}
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err, w.Body.String())
	}
	if got.Context == nil || got.Context.Used != 45400 || got.Context.Window != 200000 || got.Context.Percent != 23 {
		t.Fatalf("context = %+v in %s", got.Context, w.Body)
	}
}

func TestTranscriptContextOmittedNonClaude(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	fake := tmux.NewFake()
	fake.Set("pi", "show", "-t", "%3", "-pv", tmux.PaneAgent)
	fake.Set("s1", "show", "-t", "%3", "-pv", tmux.PaneSessionID)
	fake.Set("idle", "show", "-t", "%3", "-pv", tmux.PaneStatusOpt)
	defer tmux.SetRunner(fake)()
	s := &server{token: "secret", dir: t.TempDir()}

	w := request(s, "GET", "/api/agents/%253/transcript", "", true)
	if strings.Contains(w.Body.String(), `"context"`) {
		t.Fatalf("non-Claude harness has context: %s", w.Body)
	}
}
