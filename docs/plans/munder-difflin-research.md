# Munder Difflin research (ticket 158)

Source: github.com/HarnessMD/munder-difflin (MIT code; bundled art is under a separate LICENSE-ASSETS, not MIT). Read: README, HIVE.md, SPEC.md, MEMORY_GRAPH_SPEC.md, DESIGN.md, docs/ARCHITECTURE.md, and source files named below (read only, not run). Ideas only: no code or art copied.

## What they do that tagent lacks

| Munder Difflin | Evidence | tagent today | Gap |
|---|---|---|---|
| Pixel-art office floor, agent as character | DESIGN.md, `scene/office/` | Sidebar, zoomed dashboard, web board | Cosmetic; skip |
| God agent routes work; routine items self-resolved; critical items (destructive ops, spend, scope) surfaced to human | HIVE.md §2 point 3 | Quota-tier routing (docs/routing.md); human gate is `blocked` status | No escalation policy for routine vs critical |
| "Ask me" tab: every human-only item, with downstream cascade | `AskMeTab.tsx` | Blocked ticket shows reason and "Reply to unblock" (docs/board.md §Replying) | Partial: no cross-board inbox |
| Circuit breaker: loop, no-progress, velocity, error storm, cost | `src/main/breaker.ts`, ARCHITECTURE.md | `internal/board/loopcap.go` caps rejections only (`max_loops`) | No error-storm or spend trip |
| Per-agent token caps per period | `breaker.ts` (`agentTokenCaps`), `shared/tokenLimits` | `internal/usage` counts; `internal/quota` is per provider | Measured, not enforced per agent |
| Inbound webhooks start agent work, checked against service signatures (GitHub/Linear/Telegram) | `InboundIntegrations.tsx`, `triggers/`, `serviceWebhooks.ts` | Outbound `notify` POST only (`internal/notify/remote.go`); schedules are timers (`internal/schedule`) | No inbound trigger endpoint |
| Add Agent dialog with templates | `AddAgentModal.tsx` | `web/src/lib/roles.ts` `roleTemplate` writes a blank body | No template picker |
| Engine readiness cards with in-app Install | `CliLoginModal.tsx`, `CliMissingCard.tsx`, `LimitsChip.tsx` | `internal/install` and `tagent setup` are CLI only | No web readiness panel |
| First-run onboarding wizard | `OnboardingWizard.tsx` | `tagent setup` CLI; no web walkthrough | No guided first run in web |
| Hive: one git repo of plain files, single committer, per-agent write dirs | HIVE.md §1–3 | `.tasks/` files + `internal/sharedctx` | Largely equal; skip |
| Slack threads: channel messages routed into per-thread agent conversations (`thread_ts`) | `src/main/slack.ts`, `slackInbound.ts`, `slackPoller.ts`, `inboundTemp.ts:39` | None (no Slack code in `internal/` or `web/src`) | Gap, but skip: chat integration is outside local-first scope |
| Command Center: one panel with terminal, floor, tasks, Ask me, triggers, trigger history, memory, graph, activity, skills, workers tabs | `CommandCenterPanel.tsx` (`TABS`) | Separate pages: board, memory, routing, workflows, library; no combined orchestrator view | Partial: no single panel beside the orchestrator terminal |
| Memory graph (agents, messages, topics) plus MemPalace CLI shared palace with per-agent wings and a search panel | `MEMORY_GRAPH_SPEC.md`; HIVE.md Phase 3 (lines 182–194) | `internal/memgraph` with web Memory page Graph tab (docs/board.md §Memory graph); `internal/ummem` | Partly equal; no message or activity edges and no per-agent palace; skip for now |

## What tagent does better

- Real tmux panes: works with any CLI, survives restarts, attachable from a terminal. Munder uses node-pty in Electron.
- Declarative board flows: dependencies, review loops, retry, `max_loops`, blocked reasons (docs/board.md).
- Quota-aware routing across providers (docs/routing.md), with spill thresholds and tiers.
- Local memory: `internal/memgraph` and `internal/ummem` (FTS, redaction). Munder's memory is markdown plus the MemPalace CLI (HIVE.md Phase 3). The MCP option in HIVE.md §2 point 4 is an older future note, superseded by that CLI decision.
- Checkpoints, worktrees, local PR flow, phone notifications, extension SDK, skill/MCP library with import and exclusive mode.

## Ranked adoptable ideas (max 5)

1. **Spend and error-storm circuit breaker per agent** — Effort M, value high. Trip a ticket to `blocked` when an agent exceeds a token cap for its period or hits N consecutive errors. Touches `internal/usage`, `internal/quota`, `internal/board/loopcap.go`, `internal/board/board.go`, `docs/board.md`. Next ticket: "Per-role token cap and error-storm breaker".
2. **Inbound webhook trigger** — Effort S–M, value medium-high. Authenticated POST starts a ticket from a template, reusing the schedule fire path. Use a shared secret, not service signatures, in v1. Touches `internal/schedule`, `internal/web/server.go`, `internal/config/config.go`. Next ticket: "Authenticated webhook trigger for tickets".
3. **Cross-board "Ask me" inbox** — Effort S, value medium. One web view lists every blocked ticket with its question and reuses the existing reply flow. Touches `web/src/components/BoardDrawer.tsx`, `web/src/components/Board.tsx`, `internal/web/` (state endpoint). Next ticket: "Ask-me inbox for blocked tickets".
4. **Engine readiness panel with Install hint** — Effort S, value medium. Web cards show each provider CLI installed or logged in, with the install command. Touches `internal/setup/setup.go`, `internal/install/`, `web/src/components/SettingsPage.tsx`. Next ticket: "Web engine readiness cards".
5. **Role templates and first-run walkthrough** — Effort M, value low-medium. Template picker in the agent-create flow and a short onboarding. Touches `web/src/lib/roles.ts`, `web/src/components/AgentsPage.tsx`, `internal/web/roles.go`. Next ticket: "Role templates dialog".

Skip: pixel office, Slack threads (chat integration, out of local-first scope), hive-as-git (already close), memory graph (tagent already ships one).

## Follow-up tickets

Created on the tagent board from ideas 1–5 (titles above). Each is one dev session.
