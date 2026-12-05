package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"tagent/internal/exitcode"
	"testing"
	"time"
)

func memoryTestRepo(t *testing.T) {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("TMUX_PANE", "")
	dir := t.TempDir()
	if out, err := exec.Command("git", "init", "-q", dir).CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	t.Chdir(dir)
}

func TestMemoryUsage(t *testing.T) {
	memoryTestRepo(t)
	var out, errb bytes.Buffer
	if code := cmdMemory(nil, &out, &errb); code != exitcode.Usage {
		t.Fatalf("no subcommand: exit %d", code)
	}
	if code := cmdMemory([]string{"bogus"}, &out, &errb); code != exitcode.Usage {
		t.Fatalf("unknown subcommand: exit %d", code)
	}
}

func TestMemoryBadScope(t *testing.T) {
	memoryTestRepo(t)
	var out, errb bytes.Buffer
	if code := cmdMemory([]string{"check", "--scope=both"}, &out, &errb); code != exitcode.Usage {
		t.Fatalf("bad scope: exit %d", code)
	}
}

func TestMemoryAgentCannotDeleteViaCLI(t *testing.T) {
	memoryTestRepo(t)
	var out, errb bytes.Buffer
	if code := runMemory([]string{"add-node", "--label=a", "--kind=text", "--content=b"}, "pm", &out, &errb); code != exitcode.OK {
		t.Fatalf("add: %d %s", code, errb.String())
	}
	var n struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(out.Bytes(), &n); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if code := runMemory([]string{"rm-node", n.ID}, "pm", &out, &errb); code == exitcode.OK {
		t.Fatal("agent rm-node succeeded")
	}
	if code := runMemory([]string{"rm-node", n.ID}, "user", &out, &errb); code != exitcode.OK {
		t.Fatalf("user rm-node failed: %s", errb.String())
	}
}

func TestMemorySearchNoGraphIsEmpty(t *testing.T) {
	memoryTestRepo(t)
	var out, errb bytes.Buffer
	if code := runMemory([]string{"search", "anything"}, "user", &out, &errb); code != exitcode.OK {
		t.Fatalf("exit %d: %s", code, errb.String())
	}
	if strings.TrimSpace(out.String()) != "null" {
		t.Fatalf("search output = %q", out.String())
	}
}

func TestMCPMemoryBadArgs(t *testing.T) {
	memoryTestRepo(t)
	resp := handleMCP(".", mcpRequest{
		ID:     json.RawMessage("1"),
		Method: "tools/call",
		Params: json.RawMessage(`{"name":"memory_show","arguments":{"id":5}}`),
	})
	res := resp.Result.(map[string]any)
	if res["isError"] != true {
		t.Fatalf("want isError for non-string id, got %v", res)
	}
}

func TestMCPMemoryAddAndSearch(t *testing.T) {
	memoryTestRepo(t)
	call := func(args string) map[string]any {
		resp := handleMCP(".", mcpRequest{
			ID:     json.RawMessage("1"),
			Method: "tools/call",
			Params: json.RawMessage(`{"name":"memory_add_node","arguments":` + args + `}`),
		})
		return resp.Result.(map[string]any)
	}
	if res := call(`{"label":"Deploy note","kind":"text","content":"ship on fridays"}`); res["isError"] != false {
		t.Fatalf("add failed: %v", res)
	}
	resp := handleMCP(".", mcpRequest{
		ID:     json.RawMessage("2"),
		Method: "tools/call",
		Params: json.RawMessage(`{"name":"memory_search","arguments":{"query":"fridays","scope":"repo"}}`),
	})
	text := resp.Result.(map[string]any)["content"].([]map[string]any)[0]["text"].(string)
	if !strings.Contains(text, "Deploy note") {
		t.Fatalf("search did not find node: %s", text)
	}
}

func recallHits(t *testing.T, out string) []recallHit {
	t.Helper()
	var hits []recallHit
	if err := json.Unmarshal([]byte(out), &hits); err != nil {
		t.Fatalf("recall output is not JSON: %v\n%s", err, out)
	}
	return hits
}

func TestRecallCaptureRedactForget(t *testing.T) {
	memoryTestRepo(t)
	var out, errb bytes.Buffer
	if code := runMemory([]string{"recall", "deploy"}, "user", &out, &errb); code != exitcode.OK {
		t.Fatalf("recall before any capture: exit %d: %s", code, errb.String())
	}
	if strings.TrimSpace(out.String()) != "[]" {
		t.Fatalf("recall before any capture = %q", out.String())
	}
	if _, err := os.Stat(".tasks/ummem.db"); err == nil {
		t.Fatal("recall created the database")
	}

	capture := []string{"capture", "--source=chat", "--session=s1", "--role=user",
		"--text=deploy to staging with key sk-abcdefghijklmnopqrstuvwx1234 today"}
	out.Reset()
	if code := runMemory(capture, "user", &out, &errb); code != exitcode.OK {
		t.Fatalf("capture: exit %d: %s", code, errb.String())
	}
	id := strings.TrimSpace(out.String())
	if id == "" {
		t.Fatal("capture printed no trace id")
	}

	out.Reset()
	if code := runMemory([]string{"recall", "deploy", "staging"}, "user", &out, &errb); code != exitcode.OK {
		t.Fatalf("recall: exit %d: %s", code, errb.String())
	}
	hits := recallHits(t, out.String())
	if len(hits) != 1 {
		t.Fatalf("recall hits = %d, want 1: %s", len(hits), out.String())
	}
	if !strings.Contains(hits[0].Text, "[REDACTED:apikey]") || strings.Contains(out.String(), "sk-abcdef") {
		t.Fatalf("secret not redacted in recall: %s", out.String())
	}
	if len(hits[0].TraceIDs) != 1 || strconv.FormatInt(hits[0].TraceIDs[0], 10) != id {
		t.Fatalf("trace ids %v, captured id %s", hits[0].TraceIDs, id)
	}

	out.Reset()
	if code := runMemory([]string{"forget", id}, "pm", &out, &errb); code == exitcode.OK {
		t.Fatal("agent forget succeeded")
	}
	if code := runMemory([]string{"forget", id}, "user", &out, &errb); code != exitcode.OK {
		t.Fatalf("user forget: exit %d: %s", code, errb.String())
	}
	out.Reset()
	if code := runMemory([]string{"recall", "deploy"}, "user", &out, &errb); code != exitcode.OK {
		t.Fatalf("recall after forget: exit %d", code)
	}
	if strings.TrimSpace(out.String()) != "[]" {
		t.Fatalf("forgotten turn still recalled: %s", out.String())
	}
}

func TestCaptureErrorsAndIdempotency(t *testing.T) {
	memoryTestRepo(t)
	var out, errb bytes.Buffer
	run := func(args ...string) int {
		out.Reset()
		errb.Reset()
		return runMemory(append([]string{"capture"}, args...), "user", &out, &errb)
	}
	if code := run("--text=hello"); code != exitcode.Usage {
		t.Fatalf("missing --source: exit %d", code)
	}
	if code := run("--source=chat", "--text=   "); code != exitcode.Usage {
		t.Fatalf("blank text: exit %d", code)
	}
	if code := run("--source=chat", "--external-id=t1", "--text=first version"); code != exitcode.OK {
		t.Fatalf("first capture: exit %d: %s", code, errb.String())
	}
	first := strings.TrimSpace(out.String())
	if code := run("--source=chat", "--external-id=t1", "--text=first version"); code != exitcode.OK || strings.TrimSpace(out.String()) != first {
		t.Fatalf("same key and content should return the same id: exit %d, %q", code, out.String())
	}
	if code := run("--source=chat", "--external-id=t1", "--text=edited"); code != exitcode.Failure {
		t.Fatalf("conflicting content: exit %d", code)
	}
	out.Reset()
	if code := runMemory([]string{"forget", first}, "user", &out, &errb); code != exitcode.OK {
		t.Fatalf("forget: exit %d", code)
	}
	if code := run("--source=chat", "--external-id=t1", "--text=first version"); code != exitcode.Failure {
		t.Fatalf("tombstoned key recaptured: exit %d", code)
	}
	if code := runMemory([]string{"forget", "999999"}, "user", &out, &errb); code != exitcode.Failure {
		t.Fatalf("forget unknown trace: exit %d", code)
	}
}

func TestCaptureReadsStdin(t *testing.T) {
	memoryTestRepo(t)
	old := memoryIn
	memoryIn = strings.NewReader("standup notes about flaky tests")
	t.Cleanup(func() { memoryIn = old })
	var out, errb bytes.Buffer
	if code := runMemory([]string{"capture", "--source=tool"}, "user", &out, &errb); code != exitcode.OK {
		t.Fatalf("stdin capture: exit %d: %s", code, errb.String())
	}
	out.Reset()
	if code := runMemory([]string{"recall", "flaky"}, "user", &out, &errb); code != exitcode.OK {
		t.Fatalf("recall: exit %d", code)
	}
	if hits := recallHits(t, out.String()); len(hits) != 1 {
		t.Fatalf("stdin turn not recalled: %s", out.String())
	}
}

func TestRecallArgs(t *testing.T) {
	memoryTestRepo(t)
	var out, errb bytes.Buffer
	if code := runMemory([]string{"recall"}, "user", &out, &errb); code != exitcode.Usage {
		t.Fatalf("no words: exit %d", code)
	}
	if code := runMemory([]string{"recall", "x", "--min-ratio=2"}, "user", &out, &errb); code != exitcode.Usage {
		t.Fatalf("bad min-ratio: exit %d", code)
	}
	if code := runMemory([]string{"recall", "x", "--since=soon"}, "user", &out, &errb); code != exitcode.Usage {
		t.Fatalf("bad since: exit %d", code)
	}
}

func TestParseSince(t *testing.T) {
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.Local)
	cases := map[string]time.Time{
		"":           {},
		"72h":        now.Add(-72 * time.Hour),
		"7d":         now.AddDate(0, 0, -7),
		"2026-11-01": time.Date(2026, 11, 1, 0, 0, 0, 0, time.Local),
	}
	for in, want := range cases {
		got, err := parseSince(in, now)
		if err != nil || !got.Equal(want) {
			t.Fatalf("parseSince(%q) = %v, %v; want %v", in, got, err, want)
		}
	}
	if _, err := parseSince("soon", now); err == nil {
		t.Fatal("parseSince accepted garbage")
	}
}

func TestMCPMemoryCaptureAndRecall(t *testing.T) {
	memoryTestRepo(t)
	call := func(id, name, args string) map[string]any {
		resp := handleMCP(".", mcpRequest{
			ID:     json.RawMessage(id),
			Method: "tools/call",
			Params: json.RawMessage(`{"name":"` + name + `","arguments":` + args + `}`),
		})
		return resp.Result.(map[string]any)
	}
	text := func(res map[string]any) string {
		return res["content"].([]map[string]any)[0]["text"].(string)
	}

	if res := call("1", "memory_capture", `{"text":"ship the release on fridays","source":"chat","role":"user","session":"s1","external_id":"t1"}`); res["isError"] != false {
		t.Fatalf("capture failed: %v", res)
	}
	res := call("2", "memory_recall", `{"query":"release fridays","limit":2}`)
	if res["isError"] != false {
		t.Fatalf("recall failed: %v", res)
	}
	if hits := recallHits(t, text(res)); len(hits) != 1 || !strings.Contains(hits[0].Text, "fridays") {
		t.Fatalf("recall hits: %s", text(res))
	}
	if res := call("3", "memory_recall", `{"query":"release","limit":"11"}`); res["isError"] != true {
		t.Fatalf("limit 11 should be a tool error: %v", res)
	}
	if res := call("4", "memory_capture", `{"text":"no source here"}`); res["isError"] != true {
		t.Fatalf("missing source should be a tool error: %v", res)
	}
}
