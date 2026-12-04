package tasks

import (
	"tagent/internal/notify"
	"tagent/internal/tmux"
)

// Pane is the tmux access tasks needs. The default is the tmux package; a test
// swaps it with SetPane.
type Pane interface {
	Option(pane, key string) string
	TicketPanes() ([]tmux.TicketPane, error)
	BoardPanes() ([]tmux.PaneInfo, error)
	Kill(paneID string)
}

type tmuxPane struct{}

func (tmuxPane) Option(pane, key string) string          { return tmux.GetPaneOptionValue(pane, key) }
func (tmuxPane) TicketPanes() ([]tmux.TicketPane, error) { return tmux.TicketPanes() }
func (tmuxPane) BoardPanes() ([]tmux.PaneInfo, error)    { return tmux.BoardPanes() }
func (tmuxPane) Kill(paneID string)                      { tmux.RunTmux("kill-pane", "-t", paneID) }

var paneAPI Pane = tmuxPane{}

// Notifier pushes a message to the person (the phone). The default is the notify package.
type Notifier interface {
	Send(title, body string)
}

type phoneNotifier struct{}

func (phoneNotifier) Send(title, body string) { notify.Send(title, body) }

var notifier Notifier = phoneNotifier{}

// Recall stores ticket events as traces and builds the past-context block for a
// fresh dispatch. The default is the repo's ummem store (memory.go).
type Recall interface {
	Capture(scope string, items []TraceEvent)
	Prompt(scope string, t Task, m MemoryConfig) string
}

var recaller Recall = ummemRecall{}

// SetRecall replaces the Recall and returns a restore function. Only used in tests.
func SetRecall(r Recall) (restore func()) {
	prev := recaller
	recaller = r
	return func() { recaller = prev }
}

// SetNotifier replaces the Notifier and returns a restore function. Only used in tests.
func SetNotifier(n Notifier) (restore func()) {
	prev := notifier
	notifier = n
	return func() { notifier = prev }
}

// SetPane replaces the Pane and returns a restore function. Only used in tests:
//
//	defer SetPane(fake)()
func SetPane(p Pane) (restore func()) {
	prev := paneAPI
	paneAPI = p
	return func() { paneAPI = prev }
}
