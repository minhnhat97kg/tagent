package tasks

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"tagent/internal/tmux"
)

type fakePane struct {
	ticketPanes []tmux.TicketPane
	killed      []string
}

func (p *fakePane) Option(string, string) string            { return "" }
func (p *fakePane) TicketPanes() ([]tmux.TicketPane, error) { return p.ticketPanes, nil }
func (p *fakePane) BoardPanes() ([]tmux.PaneInfo, error)    { return nil, nil }
func (p *fakePane) Kill(paneID string)                      { p.killed = append(p.killed, paneID) }

type fakeNotifier struct{ titles []string }

func (n *fakeNotifier) Send(title, body string) { n.titles = append(n.titles, title) }

type fakeRecall struct {
	captured []TraceEvent
	prompts  int
}

func (r *fakeRecall) Capture(_ string, items []TraceEvent) { r.captured = append(r.captured, items...) }
func (r *fakeRecall) Prompt(string, Task, MemoryConfig) string {
	r.prompts++
	return "MEMO"
}

// TestSeamsCarryTicketSideEffects drives a ticket to blocked and then done through
// the three seams, so notify, capture and pane kill all go to the fakes.
func TestSeamsCarryTicketSideEffects(t *testing.T) {
	dir, scope := testBoard(t)
	if err := SaveBoardConfig(dir, []byte("statuses: [{id: todo}, {id: doing}, {id: blocked}, {id: done}]")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMUX_PANE", "")
	ticket, err := Add(scope, "Fix login", nil)
	if err != nil {
		t.Fatal(err)
	}
	pane := &fakePane{ticketPanes: []tmux.TicketPane{{PaneID: "%7", Ticket: scope + "#" + ticket.ID}}}
	note := &fakeNotifier{}
	rec := &fakeRecall{}
	defer SetPane(pane)()
	defer SetNotifier(note)()
	defer SetRecall(rec)()

	if err := Move(scope, ticket.ID, "doing", ""); err != nil {
		t.Fatal(err)
	}
	if err := Move(scope, ticket.ID, "blocked", "which API key?"); err != nil {
		t.Fatal(err)
	}
	if len(note.titles) != 1 || note.titles[0] != "Ticket blocked" {
		t.Fatalf("notify after blocked: %q", note.titles)
	}
	if len(rec.captured) == 0 || rec.captured[0].text != "which API key?" {
		t.Fatalf("capture after blocked: %+v", rec.captured)
	}
	if len(pane.killed) != 0 {
		t.Fatalf("panes killed before done: %v", pane.killed)
	}
	if _, err := Update(scope, ticket.ID, "done", nil); err != nil {
		t.Fatal(err)
	}
	if len(note.titles) != 2 || note.titles[1] != "Ticket done" {
		t.Fatalf("notify after done: %q", note.titles)
	}
	if len(pane.killed) != 1 || pane.killed[0] != "%7" {
		t.Fatalf("killed panes: %v", pane.killed)
	}
}

// TestNoDirectTmuxOrNotifyOutsideSeams keeps the seams honest: only ports.go may
// reach tmux pane queries, pane kills or notify.Send from this package.
func TestNoDirectTmuxOrNotifyOutsideSeams(t *testing.T) {
	banned := []string{"tmux.RunTmux(", "tmux.GetPaneOptionValue(", "tmux.TicketPanes(", "tmux.BoardPanes(", "notify.Send("}
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || filepath.Ext(name) != ".go" || strings.HasSuffix(name, "_test.go") || name == "ports.go" {
			continue
		}
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		for _, b := range banned {
			if strings.Contains(string(src), b) {
				t.Errorf("%s calls %s; go through the seam in ports.go", name, b)
			}
		}
	}
}
