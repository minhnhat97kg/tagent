package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"tagent/internal/exitcode"
	"tagent/internal/taskcli"
	"tagent/internal/tasks"
	"testing"
)

func TestTaskAttachmentsCommand(t *testing.T) {
	t.Setenv("TMUX_AGENT_CONTEXT_DIR", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	dir := t.TempDir()
	t.Chdir(dir)
	task, err := tasks.Add(tasks.Scope(dir), "Files", nil)
	if err != nil {
		t.Fatal(err)
	}
	var out, stderr bytes.Buffer
	if code := taskcli.Cmd([]string{"attachments"}, &out, &stderr); code != exitcode.Usage {
		t.Fatal(code)
	}
	out.Reset()
	stderr.Reset()
	if code := taskcli.Cmd([]string{"attachments", task.ID}, &out, &stderr); code != exitcode.OK || out.Len() != 0 {
		t.Fatal(code, out.String(), stderr.String())
	}
	p := filepath.Join(dir, "ci.log")
	os.WriteFile(p, []byte("passed"), 0600)
	if err = tasks.Comment(tasks.Scope(dir), task.ID, "ci", "", []string{p}); err != nil {
		t.Fatal(err)
	}
	if code := taskcli.Cmd([]string{"attachments", task.ID}, &out, &stderr); code != exitcode.OK || !strings.Contains(out.String(), "ci.log") || !strings.Contains(out.String(), "6 bytes") {
		t.Fatal(code, out.String(), stderr.String())
	}
	if code := taskcli.Cmd([]string{"attachments", "../escape"}, &out, &stderr); code == exitcode.OK {
		t.Fatal("invalid id")
	}
}
