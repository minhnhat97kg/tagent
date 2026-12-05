package web

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"tagent/internal/tasks"
	"tagent/internal/workplace"
)

// diffGit runs git in dir and returns its trimmed output.
func diffGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %s", strings.Join(args, " "), out)
	}
	return strings.TrimSpace(string(out))
}

// diffRepo is a git repo with one commit, one file and a feature recipe.
func diffRepo(t *testing.T) string {
	t.Helper()
	t.Setenv("TMUX_AGENT_CONTEXT_DIR", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	for k, v := range map[string]string{"GIT_AUTHOR_NAME": "test", "GIT_AUTHOR_EMAIL": "test@test", "GIT_COMMITTER_NAME": "test", "GIT_COMMITTER_EMAIL": "test@test"} {
		t.Setenv(k, v)
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	diffGit(t, dir, "init", "-q", "-b", "main")
	if err := os.MkdirAll(filepath.Join(dir, ".tasks", "workflows"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".tasks", "workflows", "feature.yml"), []byte("jobs:\n  build: {agent: dev}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("base\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	diffGit(t, dir, "add", "-A")
	diffGit(t, dir, "commit", "-qm", "base")
	return dir
}

// diffGet is one GET /api/tasks/<id>/diff.
func diffGet(t *testing.T, dir, id string) (int, diffView) {
	t.Helper()
	r := httptest.NewRequest("GET", "/api/tasks/"+id+"/diff?dir="+dir, nil)
	r.SetPathValue("id", id)
	w := httptest.NewRecorder()
	(&server{dir: dir}).ticketDiff(w, r)
	var v diffView
	if w.Code != 200 {
		t.Logf("%d %s", w.Code, strings.TrimSpace(w.Body.String()))
	}
	if w.Code == 200 {
		if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
			t.Fatal(err)
		}
	}
	return w.Code, v
}

// TestTicketDiffWorktree shows committed, uncommitted and untracked work.
func TestTicketDiffWorktree(t *testing.T) {
	dir := diffRepo(t)
	task, err := tasks.Add(tasks.Scope(dir), "Drawer diff", nil, tasks.MutationOptions{Workflow: "feature"})
	if err != nil {
		t.Fatal(err)
	}
	wt, err := (workplace.Git{}).Create(dir, task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wt, "f.txt"), []byte("committed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	diffGit(t, wt, "add", "-A")
	diffGit(t, wt, "commit", "-qm", "work")
	if err := os.WriteFile(filepath.Join(wt, "a.txt"), []byte("uncommitted\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wt, "u.txt"), []byte("untracked\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, v := diffGet(t, dir, task.ID)
	if code != 200 || v.Source != "worktree" {
		t.Fatalf("%d %+v", code, v)
	}
	for _, want := range []string{"b/f.txt", "+committed", "b/a.txt", "+uncommitted", "b/u.txt", "+untracked"} {
		if !strings.Contains(v.Diff, want) {
			t.Errorf("diff misses %q:\n%s", want, v.Diff)
		}
	}
}

// TestTicketDiffDoneFromRange reads the range the merge note recorded.
func TestTicketDiffDoneFromRange(t *testing.T) {
	dir := diffRepo(t)
	scope := tasks.Scope(dir)
	task, err := tasks.Add(scope, "Drawer diff", nil, tasks.MutationOptions{Workflow: "feature"})
	if err != nil {
		t.Fatal(err)
	}
	wt, err := (workplace.Git{}).Create(dir, task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wt, "f.txt"), []byte("merged\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	diffGit(t, wt, "add", "-A")
	diffGit(t, wt, "commit", "-qm", "work")
	note, err := (workplace.Git{}).Gate(dir, task.ID, "Drawer diff", nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(note, "..") {
		t.Fatalf("merge note has no range: %q", note)
	}
	if err := tasks.Comment(scope, task.ID, "tagent", note, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := tasks.Update(scope, task.ID, "done", nil); err != nil {
		t.Fatal(err)
	}
	// The worktree is still there: the recorded range must win.
	code, v := diffGet(t, dir, task.ID)
	if code != 200 || v.Source != "commits" || !strings.Contains(v.Diff, "+merged") {
		t.Fatalf("%d %+v:\n%s", code, v, v.Diff)
	}
}

// TestTicketDiffDoneFromGrep finds older tickets by their commit messages. The
// id must match exactly: #18 never picks up (#189).
func TestTicketDiffDoneFromGrep(t *testing.T) {
	dir := diffRepo(t)
	scope := tasks.Scope(dir)
	var task tasks.Task
	for {
		var err error
		if task, err = tasks.Add(scope, "Drawer diff", nil, tasks.MutationOptions{Workflow: "feature"}); err != nil {
			t.Fatal(err)
		}
		if task.ID == "18" {
			break
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "b18.txt"), []byte("eighteen\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	diffGit(t, dir, "add", "-A")
	diffGit(t, dir, "commit", "-qm", "work (#18)")
	if err := os.WriteFile(filepath.Join(dir, "b189.txt"), []byte("other\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	diffGit(t, dir, "add", "-A")
	diffGit(t, dir, "commit", "-qm", "work (#189)")
	if _, err := tasks.Update(scope, task.ID, "done", nil); err != nil {
		t.Fatal(err)
	}
	code, v := diffGet(t, dir, task.ID)
	if code != 200 || !strings.Contains(v.Diff, "b18.txt") {
		t.Fatalf("%d %+v:\n%s", code, v, v.Diff)
	}
	if strings.Contains(v.Diff, "b189.txt") {
		t.Fatalf("ticket 18 picked up the commit of 189:\n%s", v.Diff)
	}
}

// TestTicketDiffNone reports why there is nothing to show instead of guessing.
func TestTicketDiffNone(t *testing.T) {
	plain := t.TempDir()
	t.Setenv("TMUX_AGENT_CONTEXT_DIR", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	task, err := tasks.Add(tasks.Scope(plain), "No repo", nil)
	if err != nil {
		t.Fatal(err)
	}
	if code, v := diffGet(t, plain, task.ID); code != 200 || v.Diff != "" || !strings.Contains(v.Reason, "not a git repository") {
		t.Fatalf("%d %+v", code, v)
	}

	dir := diffRepo(t)
	if err := os.WriteFile(filepath.Join(dir, ".tasks", "workflows", "folder.yml"), []byte("workplace: folder\njobs:\n  build: {agent: dev}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	folder, err := tasks.Add(tasks.Scope(dir), "Folder ticket", nil, tasks.MutationOptions{Workflow: "folder"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tasks.Update(tasks.Scope(dir), folder.ID, "done", nil); err != nil {
		t.Fatal(err)
	}
	if code, v := diffGet(t, dir, folder.ID); code != 200 || !strings.Contains(v.Reason, "folder") {
		t.Fatalf("%d %+v", code, v)
	}

	r := httptest.NewRequest("GET", "/api/tasks/404/diff?dir="+dir, nil)
	r.SetPathValue("id", "404")
	w := httptest.NewRecorder()
	(&server{dir: dir}).ticketDiff(w, r)
	if w.Code != 404 {
		t.Fatalf("unknown ticket: %d %s", w.Code, w.Body.String())
	}
}

// TestTicketDiffAWorkflowlessTicketIsNotGuessed: a missing recipe shows its reason.
func TestTicketDiffAWorkflowlessTicketIsNotGuessed(t *testing.T) {
	dir := diffRepo(t)
	task, err := tasks.Add(tasks.Scope(dir), "No recipe", nil, tasks.MutationOptions{Workflow: "feature"})
	if err != nil {
		t.Fatal(err)
	}
	diffGit(t, dir, "rm", "-q", filepath.Join(".tasks", "workflows", "feature.yml"))
	if code, v := diffGet(t, dir, task.ID); code != 200 || v.Diff != "" || v.Reason == "" {
		t.Fatalf("%d %+v", code, v)
	}
}
