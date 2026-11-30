# Universal Memory (ummem)

`internal/ummem` is a local-first, evidence-based memory store on SQLite. It keeps captured turns as
the source of truth and derives everything else (context units, full-text indexes) from them, so
the derived data can always be rebuilt. It is separate from the memory graph (`internal/memgraph`,
see [board.md](board.md#memory-graph)) and does not import it.

Agents reach it through `tagent memory recall|capture|forget` and the MCP tools `memory_recall` and
`memory_capture` ([mcp.md](mcp.md)). Nothing is captured or injected automatically: an agent or the
user decides what to store and when to look it up.

## Architecture

```
capture ──► redact ──► traces (evidence, never edited)
                          │
                          ├──► turn unit   (1 trace)       ──► fts_text (words)  + fts_code (trigram)
                          └──► window unit (N turns, N=3)  ──► fts_text (words)
                                  │
recall ──► query builder ──► FTS5 bm25 ──► filters ──► dedupe ──► score / size trim ──► hits
```

- **Trace**: one stored utterance or event, with project, session, source, role, timestamp and the
  redacted text. Traces are the evidence base. They are never rewritten; deletion is a tombstone.
- **Context unit**: a searchable view over traces. A `turn` unit is one trace. A `window` unit is
  `Options.WindowTurns` consecutive turns of one session (default 3, minimum 2). Each unit records
  which traces it cites (`context_unit_traces`), so every hit has provenance.
- **Derived data**: units and both FTS indexes are computed from traces. A window stores no text of
  its own; `Get` and `Search` assemble it from its live traces.
- **Scope**: `ProjectID` separates projects. In tagent the database is per repo
  (`<main repo root>/.tasks/ummem.db`, shared by worktrees, git-ignored through `.tasks/*`) and the
  project id is the constant `"repo"`, so the database survives a repo move.

## Data model (SQLite, schema version 2)

| Table | Purpose |
|---|---|
| `traces` | id, project, workspace, source, external id, session, role, ts (unix ns), text, sha256 hash, `redacted`, `tombstoned_at`. Unique on (project, session, source, external id). |
| `context_units` | id, project, workspace, `kind` (`turn`, `window`, `episode`), session, `t_start`, `t_end`, `text` (empty for windows), `search_text`, hash. |
| `context_unit_traces` | unit → trace provenance with order. Cascades when a unit is deleted. |
| `fts_text` | FTS5, `unicode61 remove_diacritics 2`, external content over `context_units.search_text`. Covers turns and windows. |
| `fts_code` | FTS5 `trigram`, external content over `context_units.text`. Covers turn units only. |

`search_text` is the unit text plus identifier parts (`fetch_user` → `fetch user`, `parseHTTPRequest` →
`parse HTTP Request`), so word search finds identifiers. Triggers keep both indexes exact because
units are only inserted or deleted, never updated.

The database opens with WAL, `foreign_keys(1)`, `busy_timeout(5000)` and a single connection
(`SetMaxOpenConns(1)`), because SQLite has one writer. The driver is `modernc.org/sqlite`
(pure Go, FTS5 compiled in).

### Migrations

`PRAGMA user_version` records how many migrations ran. Each runs in its own transaction. Never edit
a shipped migration; append a new one. A database newer than the binary is refused.

1. Foundation: tables, FTS indexes, triggers.
2. Storage: windows stop storing text; `fts_code` is rebuilt over turn units only. Schema 1
   databases are upgraded in place (`migrate_test.go`).

## Capture

`Capture(CaptureInput)` requires `Source` and non-blank `Text`.

1. Secrets are redacted before anything is stored, so a raw secret never reaches traces, units or
   indexes. Rules cover private key blocks, `Bearer` tokens, `sk-`, `ghp_`-style and `xox`-style
   keys, `AKIA` keys and `password|token|secret|api_key = value` pairs. `Trace.Redacted` records
   that something changed.
2. Idempotency key: (`ProjectID`, `SessionID`, `Source`, `ExternalID`). `ExternalID` defaults to the
   content hash.
   - same key, same content → returns the existing id, changes nothing;
   - same key, different content → `ErrConflict`;
   - tombstoned key → `ErrTombstoned` (never resurrected).
3. The trace, its turn unit and the window ending at it are written in one transaction.

## Recall

`Search(Query)` returns `[]Hit` (unit id, kind, project, text, trace ids, score). Steps:

1. **Query building.** Words are extracted (letters, digits, underscore). Stopwords are dropped
   unless the query would become empty. Every term is quoted, so FTS operators in user input cannot
   break the query.
2. **Candidates.** bm25 over `fts_text`, using AND over the terms first and OR only when AND does
   not fill the candidate cut (`candidatesPerIndex` = 50). `fts_code` (substring match) is queried
   only for code-like queries (quotes, backticks, identifiers, dotted or pathy tokens, brackets) or
   when the word index returns fewer hits than `Limit`.
3. **Filters inside the candidate query.** `ProjectID`, `Since` and `Until` are joined and filtered
   in SQL before the top-N cut. Filtering after the cut loses results when other projects dominate
   the top N; `TestSearchScopeAppliedBeforeCandidateCut` and `TestSearchTimeFilterAppliedBeforeCandidateCut` guard this.
4. **Merge** the best rank per unit across both indexes and walk units best-first.
5. **Dedupe.** A unit is kept only if none of its traces is already in a kept hit, so each trace is
   reported at most once. A lower-ranked unit that overlaps a kept hit is dropped even if it also
   cites an unreported trace.
6. **Trim.** `MinScore` (absolute), `MinScoreRatio` (fraction of the best score) and `MaxChars` (rune
   budget). The best hit is always kept. Under a budget, turn hits are taken before other kinds and
   the output stays in rank order.

Defaults used by `tagent memory recall`: `--limit 3`, `--min-ratio 0.5`, `--max-chars 1500`.

`Get(unitID)` returns a unit with its live traces in order. `Tombstone(traceID)` and
`TombstoneProject(projectID)` blank the trace text and hash, set `tombstoned_at`, delete every unit that cited the trace and rebuild
the surrounding windows without it, so the state matches a rebuild from traces and deleted text leaves
search and `Get`. `TombstoneProject` blanks all live traces of a project and deletes its units.

## Interfaces

| Surface | Commands |
|---|---|
| CLI | `tagent memory recall <words...> [--limit N] [--min-ratio F] [--max-chars N] [--since DUR]`; `capture --source S [--session ID] [--role R] [--external-id ID] (--text T \| stdin)`; `forget <trace-id>` (user only) |
| MCP | `memory_recall` (`query`; optional `limit` 1–10, `min_ratio`, `max_chars`), `memory_capture` (`text`, `source`; optional `session`, `role`, `external_id`). No delete tool: forgetting is user-only. |

`recall` on a missing database prints `[]` and does not create it. `capture` creates `.tasks/`.
`capture` exits 2 for invalid input and 1 for a conflict or tombstoned key.

## Measured behaviour

Synthetic corpora (4 projects, 40-turn sessions, 100–300 word vocabulary, planted facts). Treat the
numbers as indicative: no real-model token counts and no answer-quality check were done.

| Metric | Before tuning | After tuning |
|---|---|---|
| Search p50 at 10k / 50k traces | 76 ms / 402 ms | 6 ms / 24 ms |
| Search p95 at 50k traces | 497 ms | 77 ms |
| Storage at 50k traces | 295 MB (5.9 KB/trace) | 172 MB (3.4 KB/trace) |
| Ingest at 50k | ~950 traces/s | ~1,390 traces/s |
| recall@3, question has a rare token | 10/10 | 10/10 |
| recall@3, paraphrase without rare token (50k) | 5/10 | 8/10 |
| Injected text for an answerable question (top-3) | ~700 chars | ~530 chars (~400 with ratio 0.5 + cap 1500) |

Against replaying history, one recall costs about 100–250 tokens (chars / 4) versus roughly 3,400 for
a whole session and 43,000 for a whole project in the test corpus.

## Known limits

- Retrieval is lexical. A question that shares few words with the stored turn can miss: a 2-shared-word
  paraphrase scored 0/10 at 10k. Embeddings or query expansion are the next step for this.
- A substring that spans two turns is no longer found by `fts_code` (it indexes single turns).
- Unanswerable questions still return text, because OR-joined words match something. `MinScoreRatio`
  is relative and cannot reject a result set where every hit is weak; use `MinScore` for an absolute
  floor. About 650–830 chars are injected for such queries.
- bm25 scores all matching rows before `LIMIT`, so latency still grows with the match set (p95 at
  50k is 77–119 ms).
- `search_text` is still stored for window units, so windows are not free: storage is 3.4 KB/trace
  for roughly 250 bytes of text.
- Nothing captures conversations automatically, so recall is only as good as what was stored.

## Testing

`go test -race ./internal/ummem/...` covers capture idempotency, conflict, tombstone and
redaction, scope-before-cut, time filters, stopwords, AND/OR behaviour, substring search,
`MinScore`/`MinScoreRatio`/`MaxChars`, and the schema 1 → 2 upgrade. CLI and MCP behaviour is tested
in `cmd/tagent/memory_test.go` and `cmd/tagent/mcp_test.go`.
