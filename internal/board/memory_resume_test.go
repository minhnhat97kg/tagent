package board

import (
	"fmt"
	"strings"
	"testing"

	"tagent/internal/tasks"
)

const memoryBoard = `statuses:
  - {id: todo}
  - {id: doing, role: implementer}
  - {id: blocked}
  - {id: done}
`

// resumeSetup returns a ticket in "doing" that cites ticket 1, with n comments, and the
// action built for the status entry.
func resumeSetup(t *testing.T, cfgText string, n int) (Action, tasks.Task) {
	t.Helper()
	prev := tasks.SetMemoryMinScore(0) // test texts are short, so they score below the production floor
	t.Cleanup(func() { tasks.SetMemoryMinScore(prev) })
	dir, scope := setup(t, cfgText)
	cfg, err := tasks.LoadBoardConfig(dir)
	if err != nil {
		t.Fatal(err)
	}
	old, err := tasks.Add(scope, "Cache flush for the frobnicator", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := tasks.Comment(scope, old.ID, "dev", strings.Repeat("frobnicator cache flush must run before reconfigure. ", 12), nil); err != nil {
		t.Fatal(err)
	}
	cur, err := tasks.Add(scope, "Fix frobnicator cache flush, see #"+old.ID, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tasks.Update(scope, cur.ID, "doing", nil); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < n; i++ {
		if err := tasks.Comment(scope, cur.ID, "user", fmt.Sprintf("note %d", i), nil); err != nil {
			t.Fatal(err)
		}
	}
	cur, err = tasks.Get(scope, cur.ID)
	if err != nil {
		t.Fatal(err)
	}
	ev := tasks.Event{Kind: "status", From: "todo", To: "doing", Actor: "user"}
	actions, err := Actions(dir, cfg, ev, cur)
	if err != nil || len(actions) != 1 {
		t.Fatalf("actions=%+v err=%v", actions, err)
	}
	return actions[0], cur
}

func TestResumePromptRecallOnLongHistory(t *testing.T) {
	a, cur := resumeSetup(t, memoryBoard+"memory:\n  inject: true\n", tasks.MemoryLongHistory+3)
	got := a.ResumePrompt(0)
	if !strings.Contains(got, "Past context (may be stale") || !strings.Contains(got, "Ticket 1:") {
		t.Fatalf("long history with inject on should carry recall of the cited ticket: %q", got)
	}
	if !strings.Contains(got, "earlier comments omitted") || !strings.Contains(got, "task show "+cur.ID+" --all") {
		t.Fatalf("omission line with the show command is missing: %q", got)
	}
	if strings.Contains(got, "note 0") {
		t.Fatalf("old comments must be dropped: %q", got)
	}
	if !strings.Contains(got, fmt.Sprintf("note %d", tasks.MemoryLongHistory+2)) {
		t.Fatalf("newest comment must stay: %q", got)
	}
}

func TestResumePromptUnchangedWhenOffOrShort(t *testing.T) {
	long := tasks.MemoryLongHistory + 3
	off, _ := resumeSetup(t, memoryBoard, long)
	if got := off.ResumePrompt(0); strings.Contains(got, "Past context") || strings.Contains(got, "earlier comments omitted") || !strings.Contains(got, "note 0") {
		t.Fatalf("inject off must leave the resume prompt unchanged: %q", got)
	}
	short, _ := resumeSetup(t, memoryBoard+"memory:\n  inject: true\n", 2)
	if got := short.ResumePrompt(0); strings.Contains(got, "earlier comments omitted") || !strings.Contains(got, "note 0") {
		t.Fatalf("short history must keep every comment: %q", got)
	}
}
