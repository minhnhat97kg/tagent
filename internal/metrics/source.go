package metrics

import (
	"tagent/internal/harnessusage"
	"tagent/internal/quota"
	"tagent/internal/tmux"
	"tagent/internal/usage"
)

// UsageSource is the one read path for token, harness and quota usage.
type UsageSource interface {
	Tokens(sessionID string) (usage.Tokens, bool)
	Context(sessionID string) (usage.Context, bool)
	Harness(name string) ([]harnessusage.Reading, bool)
	Rows() []harnessusage.Row
	Quota() quota.Snapshot
	State(scope string) State
	Refresh(scope string, sessions []tmux.SessionInfo) State
}

type live struct{}

func (live) Tokens(id string) (usage.Tokens, bool)            { return usage.ForSession(id) }
func (live) Context(id string) (usage.Context, bool)          { return usage.ContextUsed(id) }
func (live) Harness(n string) ([]harnessusage.Reading, bool)  { return harnessusage.Read(n) }
func (live) Rows() []harnessusage.Row                         { return harnessusage.Rows() }
func (live) Quota() quota.Snapshot                            { return quota.Get() }
func (live) State(scope string) State                         { return Read(scope) }
func (live) Refresh(scope string, s []tmux.SessionInfo) State { return RefreshOrRead(scope, s) }

// Usage is the source callers read through; tests may swap it.
var Usage UsageSource = live{}
