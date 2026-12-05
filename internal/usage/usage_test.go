package usage

import (
	"os"
	"path/filepath"
	"testing"
)

func TestForSessionDedupesByMessageID(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", dir)
	os.MkdirAll(filepath.Join(dir, "projects", "-p"), 0o755)
	transcript := `{"type":"user","message":{"content":"hi"}}
{"type":"assistant","message":{"id":"m1","usage":{"input_tokens":10,"output_tokens":1,"cache_read_input_tokens":100}}}
{"type":"assistant","message":{"id":"m1","usage":{"input_tokens":10,"output_tokens":5,"cache_read_input_tokens":100}}}
{"type":"assistant","message":{"id":"m2","usage":{"input_tokens":20,"output_tokens":7,"cache_creation_input_tokens":3}}}
not json
`
	os.WriteFile(filepath.Join(dir, "projects", "-p", "s1.jsonl"), []byte(transcript), 0o644)
	got, ok := ForSession("s1")
	want := Tokens{In: 30, Out: 12, CacheRead: 100, CacheWrite: 3}
	if !ok || got != want {
		t.Fatalf("ForSession = %+v %v, want %+v", got, ok, want)
	}
	if got.Short() != "33 in · 12 out · 100 cached" {
		t.Errorf("Short = %q", got.Short())
	}
	if _, ok := ForSession("nope"); ok {
		t.Error("unknown session")
	}
}

func TestForSessionSplitsRates(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", dir)
	os.MkdirAll(filepath.Join(dir, "projects", "-p"), 0o755)
	// A short request, then one whose prompt (input + cache) is over 100K.
	transcript := `{"type":"assistant","message":{"id":"a","usage":{"input_tokens":5,"output_tokens":1,"cache_creation_input_tokens":10,"cache_creation":{"ephemeral_1h_input_tokens":8}}}}
{"type":"assistant","message":{"id":"b","usage":{"input_tokens":1,"output_tokens":2,"cache_read_input_tokens":100000,"cache_creation_input_tokens":4,"cache_creation":{"ephemeral_1h_input_tokens":4}}}}
`
	os.WriteFile(filepath.Join(dir, "projects", "-p", "split.jsonl"), []byte(transcript), 0o644)
	got, ok := Read("claude", "split")
	if !ok || got.CacheWrite != 14 || got.CacheWrite1h != 12 || got.Long != (Split{In: 1, Out: 2, CacheRead: 100000, CacheWrite: 4, CacheWrite1h: 4}) {
		t.Fatalf("split = %+v %v", got, ok)
	}
}

// writeSession writes a Claude transcript for session id under a temporary CLAUDE_CONFIG_DIR.
func writeSession(t *testing.T, id, body string) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", dir)
	path := filepath.Join(dir, "projects", "-p", id+".jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestContextUsedLastRequest(t *testing.T) {
	writeSession(t, "ctx", `{"type":"user","message":{"content":"hi"}}
{"type":"assistant","message":{"id":"m1","model":"claude-sonnet-5-5","usage":{"input_tokens":10,"output_tokens":1,"cache_read_input_tokens":100,"cache_creation_input_tokens":5}}}
{"type":"assistant","message":{"id":"m2","model":"claude-opus-5-5","usage":{"input_tokens":20,"output_tokens":2,"cache_read_input_tokens":200,"cache_creation_input_tokens":7}}}
{"type":"assistant","isSidechain":true,"message":{"id":"s1","model":"claude-opus-5-5","usage":{"input_tokens":900,"cache_read_input_tokens":900}}}
{"type":"assistant","sessionId":"other","message":{"id":"o1","model":"claude-opus-5-5","usage":{"input_tokens":900,"cache_read_input_tokens":900}}}
{"type":"assistant","message":{"id":"x","model":"<synthetic>","usage":{"input_tokens":0,"output_tokens":0}}}
`)
	got, ok := ContextUsed("ctx")
	if !ok || got != (Context{Used: 227, Model: "claude-opus-5-5"}) {
		t.Fatalf("ContextUsed = %+v %v, want 227 claude-opus-5-5", got, ok)
	}
}

func TestContextUsedMissingTranscript(t *testing.T) {
	writeSession(t, "exists", `{"type":"user","message":{"content":"hi"}}`)
	if _, ok := ContextUsed("nope"); ok {
		t.Error("unknown session has context")
	}
	if _, ok := ContextUsed(""); ok {
		t.Error("empty session has context")
	}
}

func TestContextUsedEmptyTranscript(t *testing.T) {
	writeSession(t, "empty", `{"type":"user","message":{"content":"hi"}}
{"type":"assistant","message":{"id":"m1","model":"claude-sonnet-5-5","usage":{"output_tokens":5}}}
`)
	if got, ok := ContextUsed("empty"); ok {
		t.Errorf("a reply without a prompt has context %+v", got)
	}
}

func TestContextUsedRefreshesOnAppend(t *testing.T) {
	path := writeSession(t, "grow", `{"type":"assistant","message":{"id":"m1","model":"claude-sonnet-5-5","usage":{"input_tokens":10,"cache_read_input_tokens":90}}}
`)
	if got, ok := ContextUsed("grow"); !ok || got.Used != 100 {
		t.Fatalf("first read = %+v %v", got, ok)
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(`{"type":"assistant","message":{"id":"m2","model":"claude-sonnet-5-5","usage":{"input_tokens":20,"cache_read_input_tokens":380}}}
`); err != nil {
		t.Fatal(err)
	}
	f.Close()
	if got, ok := ContextUsed("grow"); !ok || got.Used != 400 {
		t.Fatalf("after append = %+v %v", got, ok)
	}
}

func TestWindowForModel(t *testing.T) {
	for model, want := range map[string]int64{
		"":                                    0,
		"<synthetic>":                         0,
		"gpt-5":                               0,
		"haiku":                               200_000,
		"sonnet":                              200_000,
		"claude-sonnet-5-5":                   200_000,
		"claude-opus-5-5":                     200_000,
		"claude-sonnet-4-5-20250929[1m]":      1_000_000,
		"claude-sonnet-4-5-20250929[1m]extra": 1_000_000,
	} {
		if got := Window(model); got != want {
			t.Errorf("Window(%q) = %d, want %d", model, got, want)
		}
	}
}
