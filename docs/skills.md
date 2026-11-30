# Skills

Agents load skills through the tagent MCP server, not from files on disk. Every
harness starts with its own skills switched off, and the dispatch prompt tells the
agent where to ask. The code is `internal/skillsrc` (sources, catalog, cache) and
`cmd/tagent/mcp.go` and `cmd/tagent/skill_cmd.go` (the MCP tools and the CLI).

## Architecture

- **Native skills are off by default.** A pane with no role, or a role that selects
  no library skill, starts with the harness's own skills off:
  - claude: `--disable-slash-commands` (its help: "Disable all skills and commands").
  - pi: `--no-skills`.
  - codex: no flag. Each codex launch gets its own `CODEX_HOME` whose `skills` dir is empty.
    The user's `~/.codex/skills` is not linked any more.
  - opencode, gemini, copilot: their help names no switch, so the prompt is the only guard.
  - amp: not installed here, not checked.
  A role that selects library skills keeps the existing exclusive path: only those load.
- **One instruction in every dispatch prompt.** `board.WithSkills` appends it to each
  prompt, first or resumed, in every harness:
  > Skills: ask the tagent MCP (`skill_list`, `skill_show NAME`, `skill_search Q`) for skills and follow what it returns; do not look for local skill files.
- **Three MCP tools** (see [mcp.md](mcp.md)): `skill_list`, `skill_show {name}`, `skill_search {query}`.
  `skill_show` returns the `SKILL.md` text headed by `source: <builtin|project|user|catalog>`.
- **CLI mirror:** `tagent skill list`, `tagent skill show NAME`, `tagent skill search QUERY`.

## Sources and precedence

First match wins for a name: project, then user, then built-in. A catalog entry is
offered only when no local skill has its name.

| Source | Where | Notes |
| --- | --- | --- |
| project | `<root>/.tasks/skills/NAME/SKILL.md` | `<root>` is the main repo root, shared by worktrees |
| project | `<root>/.tasks/library/skills/NAME/SKILL.md` | the library; read here, kept for compatibility |
| user | `~/.config/tagent/skills/NAME/SKILL.md` | your own skills for every project |
| built-in | `internal/skill/SKILL.md`, embedded | the tagent CLI guide, name `tagent` |
| catalog | `internal/skillsrc/catalog.json` | public skills, fetched on demand and cached |

A skill is a directory with a `SKILL.md` whose frontmatter has `name:` and
`description:`. A malformed skill is skipped and listed as a warning; the others still list.
A skill shadowed by a higher source is also reported as a warning.

Note: the name `tagent` is reserved for the built-in skill. A project or user skill
with that name is ignored, with a warning. `tagent library init` copies the
built-in `SKILL.md` into `.tasks/library/skills/tagent`; that copy is ignored, so an
upgrade is never shadowed by a stale copy. You may delete it.

## Catalog

Each catalog entry is pinned to a full commit SHA. Only that commit's `SKILL.md` is
read. Entries were checked on 2026-11-30 with the GitHub API. The license is the
one in each skill's directory (or the repo root, for superpowers).

| Name | Repo (pinned commit) | Skill path | License | Stars | Last push |
| --- | --- | --- | --- | --- | --- |
| pdf, docx, frontend-design, webapp-testing, mcp-builder, skill-creator | anthropics/skills (`e4bb5d9`) | `skills/<name>` | Apache-2.0 (`LICENSE.txt` per skill) | 202,333 | 2026-11-16 |
| gh-fix-ci, security-threat-model, openai-docs | openai/skills (`49f948f`) | `skills/.curated/<name>` | Apache-2.0 (`LICENSE.txt` per skill) | 29,220 | 2026-10-28 |
| test-driven-development, systematic-debugging, brainstorming | obra/superpowers (`22f0b46`) | `skills/<name>` | MIT (repo `LICENSE`) | 329,883 | 2026-11-28 |

The full commit SHAs are in `internal/skillsrc/catalog.json`.

Excluded: `vercel-labs/agent-skills` (35,174 stars, pushed 2026-11-20). It has no
license file, so it is not redistributable under a known license.

Not checked: the research used the GitHub API only. The skill text itself was not
reviewed for behavior, and no skill was run.

## Fetch and cache

- The catalog is embedded, so `skill list` and `skill search` make no network request.
- `skill show NAME` fetches `raw.githubusercontent.com/<repo>/<commit>/<path>/SKILL.md`
  once, with a 10 s timeout and a 256 KB limit. The text must be UTF-8.
- The cache is `~/.cache/tagent/skills/<repo>/<commit>/<path>/SKILL.md`, with a
  SHA-256 sidecar. A file that does not match its checksum is fetched again.
- A cached skill is served with the network down (`source: catalog (cached)`). An
  uncached one fails with an error that names the repo.

## Trust model

- Catalog entries are text for the agent to read. They are never executed.
- Only `SKILL.md` is fetched. Scripts a skill mentions are not fetched, installed or
  run. `skill show` says so: "scripts not installed; need user approval before they
  are used". A separate, approved install of scripts is not built yet.
- Redirects are followed only to GitHub hosts. Catalog names come from the embedded
  list, so an arbitrary URL is never fetched.
- Names are checked: letters, digits, `.`, `-`, `_`, no `..`, no `/`. A name never
  reads outside the skill directories.
- Local skills are the user's own files and are read as they are.
- Harness skill directories (`~/.claude/skills`, `~/.codex/skills`, ...) are never
  written. `tagent install` no longer writes a skill or an instruction block there.
  Uninstall still removes the files an earlier install wrote.

## Limits

- **Remote and docker panes** have no tagent MCP server (`spawn_context.go`
  drops it). Their prompt says skills come from the tagent MCP when available
  (`SkillsHintRemote`); actual skill access depends on MCP being available there.
  Claude and pi there still start with native skills off. Codex does not: its
  `CODEX_HOME` is built on this machine, and remote/docker codex panes may retain
  native skills. This is accepted.
- **Enforcement** is the prompt only where a harness has no switch (opencode,
  gemini, copilot). An agent that ignores the instruction can still read local files.
- **Scope:** only a pane started with the new flags is covered. A pane started
  before the upgrade keeps its old session.
- **Live check:** the claude flag and the codex home were checked against the
  help text and the existing tests, not by launching a fresh pane on every harness.
