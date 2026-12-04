# Module map

This document describes how the `internal/` packages are layered and which way
dependencies may point. The rule is enforced by `internal/arch_test.go`; the
`rank` table in that file is the source of truth, and this page mirrors it.

## Dependency direction

A package may import another internal package only when the imported package
has an equal or lower rank. Dependencies point downward:

```
rank 8  web, watch, configui       front ends: HTTP/WebSocket, TUI watcher, settings screen
rank 7  sidebar                    Bubble Tea TUI
rank 6  scrape                     pane/transcript scraping; feeds TUI and web
rank 5  schedule                   scheduled jobs that drive the board
rank 4  board, agents, spawn
                                   board dispatcher; agent helpers; spawn (pane launch)
rank 3  routing, metrics, mcpserve
                                   harness routing; cost/metrics aggregation; MCP server
rank 2  tasks, hook, install, queue, roster, worktree
                                   task store and things that act on panes/tasks
rank 1  config, tmux, notify, usage, quota, harnessusage, workflow,
        sharedctx, setup, skillsrc, panes
                                   config values, tmux access, usage/quota, workflow
rank 0  apppath, activity, adapter, checkpoint, clipboard, clock, event,
        frametest, git, library, memgraph, portscan, process, report, roles,
        session, settings, skill, toollabel, transcript, ummem, version,
        vieneu, workplace
                                   leaves: paths, clocks, roles data, stores
```

`cmd/tagent` is outside `internal/` and is the top of the graph. It may import
any internal package; nothing internal may import `cmd/tagent`.

`config` holds the setting catalog, `Get`/`Set`/`Validate`, `Seed`, `ConfigFile`,
`Display` and `ReloadKeys`. It imports no board, sidebar or task code. The
settings screen (`configui`: the Bubble Tea UI, the board.yaml editor, the
library view and the `tagent config` CLI dispatch) sits above the TUI at rank 8.

## Seams

`internal/tasks/ports.go` holds the tmux, notify and recall seams (`Pane`, `Notifier`,
`Recall`). Tests swap them with `SetPane`, `SetNotifier`, `SetRecall`. Inside `tasks`,
`TestNoDirectTmuxOrNotifyOutsideSeams` checks that no other file calls the pane queries,
pane kill or `notify.Send` directly; it is a substring check, not a full audit. `board/discover.go`
reaches tmux only through `agentPaths`.

## Rules

1. Every `internal/<pkg>` directory must have a rank. A new package fails
   `TestInternalPackagesAreRanked` until it is ranked.
2. Imports must point down (`TestImportsPointDown`). Same-rank imports are
   allowed.
3. Known violations are listed in `knownViolations` in `internal/arch_test.go`.
   The list may only shrink. A new violation fails the test. Removing an entry
   that no longer occurs is also required, so the list cannot go stale. The list
   is empty today.

## Layering smells not yet addressed

These are tracked for later slices of the refactor, not enforced yet:

- The harness name list is hard-coded in about 15 places across roughly 10
  packages (`roles`, `routing`, `scrape`, `install`, `usage`, `transcript`,
  `tmux`, `sidebar`, `tasks`, `setup`, `cmd/tagent`). Adding a harness touches
  all of them.
- `tasks` calls `tmux`, `notify` and `ummem` directly; `board/discover.go`
  calls `tmux.QuerySessions` directly. These should go through small
  interfaces.
- Usage reads go through one interface, `metrics.UsageSource` (`metrics.Usage`).
- Two memory stores exist: `memgraph` and `ummem`. `docs/ummem.md` treats
  `ummem` as canonical; `memgraph` is untouched by this refactor.
- `cmd/tagent` holds about 5.5k lines of logic that belongs in `internal/`
  (CI step runner in `board_run.go`, `agentcli.go`, `task.go`; the
  MCP ticket and pane tools in `mcp.go`).

## Adding a TUI screen

`sidebar/screen.go` is the registry: `screens` are the full views (first active
wins, the list is the fallback) and `subScreens` are the sub-view bodies.
Add an entry in order. An entry that owns keys names its `panes` key, and
`screen_test.go` fails on duplicate names or a missing pane.

## Verifying a change

```sh
go build ./... && go vet ./... && go test ./...
```

`go test ./internal/` runs the architecture guard. The golden TUI test lives in
`internal/frametest` with its fixture under `internal/sidebar/testdata`.
