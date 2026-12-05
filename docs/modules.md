# Module map

This document describes how the `internal/` packages are layered and which way
dependencies may point. The rule is enforced by `internal/arch_test.go`; the
`rank` table in that file is the source of truth, and this page mirrors it.

## Dependency direction

A package may import another internal package only when the imported package
has an equal or lower rank. Dependencies point downward:

```
rank 8  web, watch, configui       front ends: HTTP/WebSocket, TUI watcher, settings screen
rank 7  sidebar, agentcli          Bubble Tea TUI; agent pane commands
rank 6  scrape                     pane/transcript scraping; feeds TUI and web
rank 5  schedule                   scheduled jobs that drive the board
rank 4  board, agents, spawn, taskcli
                                   board dispatcher; agent helpers; spawn (pane launch); task CLI
rank 3  routing, metrics, mcpserve
                                   harness routing; cost/metrics aggregation; MCP server
rank 2  tasks, hook, install, queue, roster, worktree
                                   task store and things that act on panes/tasks
rank 1  config, tmux, notify, usage, quota, harnessusage, workflow,
        sharedctx, setup, skillsrc, panes
                                   config values, tmux access, usage/quota, workflow
rank 0  apppath, activity, adapter, checkpoint, clipboard, clock, event,
        exitcode, frametest, git, library, memgraph, portscan, process, report, roles,
        session, settings, skill, toollabel, transcript, ummem, version,
        vieneu, audiocpp, asr, modelhost, workplace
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

- The harness name list is a literal in 13 non-test files (grep for `"opencode"`). Adding a harness may mean editing each of them; check each one. The built-in table in `internal/roles/harnesses.go` is the first stop.
- `tasks` reaches tmux through the `Pane` seam (`tasks/ports.go`) but calls `ummem` directly (`tasks/memory.go`). `board/discover.go` calls `tmux.QuerySessions` directly. These should go through small interfaces.
- Usage reads go through one interface, `metrics.UsageSource` (`metrics.Usage`).
- Two memory stores exist: `memgraph` and `ummem`. `docs/ummem.md` treats
  `ummem` as canonical; `memgraph` is untouched by this refactor.
- `cmd/tagent` still holds logic that belongs in `internal/`: the MCP ticket
  and pane tools in `mcp.go`. The CI step runner, agent pane commands and
  task CLI moved out (`internal/board/ci.go`, `internal/agentcli`,
  `internal/taskcli`).

## How to add

Each recipe names the files to edit, in order, and the test that guards it.
Run the verify command after each step.

### Harness

1. Add a `HarnessSpec` literal to `registry` in `internal/roles/harnesses.go`. Pick order is slice order. `roles.Register` is called only from tests today (it panics on a duplicate name); add to the literal instead.
2. If the harness sends hook events, add `internal/adapter/<name>.go` with `func init() { register(<Name>Adapter{}) }`. This is a second registry: `roles` covers spawn, install, labels, scraping and routing; `adapter` maps hook events to `event.Event`. A harness with hooks needs both.
3. A `harnesses.yml` replaces the whole built-in list, so a harness that exists only in code is missing for a user who has one.

Tests: `internal/roles/harnesses_test.go` (TestRegisteredHarness, TestRegisteredHarnessQuotaAndEffort); `cmd/tagent/registry_test.go` (TestRegisteredHarnessSeenByAllConsumers, TestSpawnArgvPerHarness). `internal/adapter/adapter_test.go` tests the registry only, not a particular adapter.

### Trigger kind

1. Add an entry to `triggerKinds` in `internal/board/triggers.go` with `names`, `to` and an optional `finish`. Kinds not in the map use `defaultTriggerKind`.
2. Add the kind to the allowlist in `internal/tasks/config.go` (near line 416). Without it, board.yaml fails with "invalid trigger kind".

Test: `TestSeamsDummyTriggerAndRule` in `internal/board/seams_test.go`. It builds its config in code, so it skips step 2, and nothing checks that the map and the allowlist agree. It swaps the global map: clean up with `t.Cleanup` and do not use `t.Parallel`.

### Action

An action is a `board.Action` (`internal/board/board.go:13`) fired by an `Executor` (`board.go:33`). There is no action registry.

1. Add a field to `Action` for the new data.
2. Set it from a plan rule (`internal/board/rules.go`) or from a trigger's `finish` (`internal/board/triggers.go`).
3. Read it in the production executor, `dispatchBoardAction` in `cmd/tagent/board.go:131`. Order matters: it returns early for `a.Close` (line 133), and `a.Skip` is handled at line 189 inside the `Run` branch. A field read after the wrong branch is silently ignored for that action, so read it where the action reaches, and cover that path in a test.

Tests: `internal/board/seams_test.go` (a recording Executor shows what the dispatcher hands over); `cmd/tagent/board_test.go` (the launch path; add a case there if the field changes what is launched).

### Rule

Rules are not self-registered. Each kind is a slice var in `internal/board/rules.go`:

- plan: `eventPlanRules`, `statusPlanRules`. Decides with `BlockReason` or `Advance`.
- hold: `defaultHoldRules`. Sends the dispatch to waiting.
- fire: `defaultFireRules`, run in order by `fireAction` (`internal/board/runner.go:116`). `hourlyRate` is not an entry in that list: it runs after it and records the fire, so it must stay last.
- failure: `defaultFailureRules`. Runs after a failed dispatch.

1. Write the func with the signature for its kind.
2. Append it to the slice at the position its effect needs. Order changes behaviour, and only tests catch a wrong position.

Test: `TestSeamsDummyTriggerAndRule` in `internal/board/seams_test.go` (a fire rule suppresses one dispatch).

### TUI screen

`internal/sidebar/screen.go` has two registries: `screens` (full views; the first active one wins, and the list stays last as the fallback) and `subScreens` (sub-view bodies, tried in order).

1. Add an entry in order. A screen that takes keys sets `pane` and `hasPane: true`.
2. If the screen has a golden frame, render it through `internal/frametest`; fixtures live under `internal/sidebar/testdata`.

Tests: `TestScreenRegistry` and `TestScreenRegistryRendersFirstActive` in `internal/sidebar/screen_test.go` (duplicate names, missing pane).

### Job type

`uses: <name>` expands a job. Register the type from `init()` with `workflow.RegisterJobType` in `internal/workflow/jobtypes.go`; `scout` in the same file is the example. A type fills defaults and returns false when the job sets a field it does not take. There is no unregister, and the map is read without a lock, so register only in `init()`.

Tests: `internal/workflow/jobtypes_test.go` (TestRegisteredJobTypeExpands, TestRegisteredJobTypeRejectsFieldAtJobLine, TestUnknownJobTypeRejected).

### New package

Add it to `rank` in `internal/arch_test.go` and to the table above. `TestInternalPackagesAreRanked` fails until you do; `TestImportsPointDown` checks its edges.

## Verifying a change

```sh
go build ./... && go vet ./... && go test ./...
```

`go test ./internal/` runs the architecture guard. The golden TUI test lives in
`internal/frametest` with its fixture under `internal/sidebar/testdata`.
