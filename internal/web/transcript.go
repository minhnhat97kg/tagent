package web

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"tagent/internal/metrics"
	"tagent/internal/queue"
	"tagent/internal/tmux"
	"tagent/internal/transcript"
	"tagent/internal/usage"
)

type transcriptJSON struct {
	Harness     string            `json:"harness"`
	Status      string            `json:"status"`
	Context     *contextJSON      `json:"context,omitempty"`
	Items       []transcript.Item `json:"items"`
	Cursor      string            `json:"cursor"`
	Reset       bool              `json:"reset"`
	More        bool              `json:"more"`
	Unsupported bool              `json:"unsupported,omitempty"`
	Unreadable  bool              `json:"unreadable,omitempty"`
	Queued      []string          `json:"queued"`
	Screen      string            `json:"screen,omitempty"`
	Ask         *transcript.Ask   `json:"ask,omitempty"`
}

// contextJSON is the open agent's last prompt against its model's context window.
type contextJSON struct {
	Used    int64 `json:"used"`
	Window  int64 `json:"window"`
	Percent int   `json:"percent"`
}

// transcript returns an agent's conversation (active branch) after ?after=<cursor>.
func (s *server) transcript(w http.ResponseWriter, r *http.Request) {
	pane := r.PathValue("pane")
	if err := agentPane(pane); err != nil {
		fail(w, err)
		return
	}
	status := string(tmux.ParsePaneStatus(tmux.GetPaneOptionValue(pane, tmux.PaneStatusOpt)))
	sessionID := tmux.GetPaneOptionValue(pane, tmux.PaneSessionID)
	out := transcriptJSON{Harness: tmux.GetPaneOptionValue(pane, tmux.PaneAgent), Status: status, Items: []transcript.Item{}, Queued: append([]string{}, queue.List(pane)...)}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	page, err := transcript.Read(ctx, out.Harness, sessionID, r.URL.Query().Get("after"))
	switch {
	case errors.Is(err, transcript.ErrUnsupported):
		out.Unsupported = true
	case err != nil:
		out.Unreadable = true
	default:
		out.Items, out.Cursor, out.Reset, out.More = page.Items, page.Cursor, page.Reset, page.More
	}
	if tmux.IsClaude(out.Harness) {
		// The last request's prompt fills the model's context window; cumulative billed tokens are not it.
		if c, ok := metrics.Usage.Context(sessionID); ok && !out.Unreadable {
			if w := usage.Window(c.Model); w > 0 && c.Used > 0 {
				out.Context = &contextJSON{Used: c.Used, Window: w, Percent: min(100, int((c.Used*100+w/2)/w))}
			}
		}
		// A pending AskUserQuestion is not in the transcript until answered; read it off the screen.
		if screen, err := tmux.CaptureTail(pane, 40); err == nil {
			if out.Ask = transcript.ParseAsk(screen); out.Ask != nil {
				out.Status = string(tmux.StatusWaiting)
			}
		}
		s.chatSize(pane, out.Ask)
	}
	if status == string(tmux.StatusWaiting) && out.Ask == nil {
		// The approval itself is answered in Terminal; Chat only shows what is being asked.
		screen, _ := tmux.CaptureTail(pane, 40)
		lines := strings.Split(strings.TrimRight(screen, "\n"), "\n")
		if len(lines) > 30 {
			lines = lines[len(lines)-30:]
		}
		out.Screen = strings.Join(lines, "\n")
	}
	writeJSON(w, out)
}

// send types a message into the agent, also while it works (the harness takes it mid-turn). Only a
// waiting agent queues it: typed text would answer the open question or approval.
func (s *server) send(w http.ResponseWriter, r *http.Request) {
	p, ok := s.paneBody(w, r)
	if !ok {
		return
	}
	if strings.TrimSpace(p.Data) == "" {
		fail(w, fmt.Errorf("empty message"))
		return
	}
	unlock := lockPaneInput(p.Pane)
	defer unlock()
	status := tmux.ParsePaneStatus(tmux.GetPaneOptionValue(p.Pane, tmux.PaneStatusOpt))
	if status == tmux.StatusWaiting {
		if _, _, err := queue.Push(p.Pane, p.Data); err != nil {
			fail(w, err)
			return
		}
		writeJSON(w, map[string]bool{"queued": true})
		return
	}
	if _, alive := tmux.PaneSessionName(p.Pane); !alive {
		fail(w, fmt.Errorf("no pane %q", p.Pane))
		return
	}
	tmux.TypeLine(p.Pane, p.Data)
	writeJSON(w, map[string]bool{"queued": false})
}

// chatSize gives a pane room while one of its questions is clipped: in Chat the Terminal is hidden, so
// a pane in a shared tmux window (or one the hidden Terminal sized at 40x10) is a few rows tall and
// Claude then hides options. Chat is the view in use while a question is open, so it takes the size
// and hands it back as soon as the question is gone.
func (s *server) chatSize(pane string, ask *transcript.Ask) {
	const viewer = "chat"
	if ask != nil && ask.Clipped {
		if _, held := s.chatClaims.Load(pane); !held && s.sizeOwners.resize(pane, viewer, terminalSize{Cols: 100, Rows: 40}, true, false) == nil && s.sizeOwners.owns(pane, viewer) {
			s.chatClaims.Store(pane, true)
		}
		return
	}
	if ask == nil {
		if _, held := s.chatClaims.LoadAndDelete(pane); held {
			_ = s.sizeOwners.release(pane, viewer)
		}
	}
}
