import { api } from "@/api"
import { ChevronDown } from "lucide-react"
import { usePoll } from "@/hooks/usePoll"
import { enc } from "@/hooks/useRoute"
import type { Task } from "@/types"

// TicketDiff is GET /api/tasks/<id>/diff: the ticket's code changes, read from git.
export type TicketDiff = { source: string; diff: string; truncated: boolean; reason: string }

// DiffFile is one file of a unified diff. Header lines never count as changes.
export type DiffFile = { name: string; header: string; added: number; removed: number; lines: string[] }

export function splitDiff(text: string): DiffFile[] {
  const files: DiffFile[] = []
  for (const line of (text || "").split("\n")) {
    if (line.startsWith("diff --git ")) {
      const m = /^diff --git a\/(.*?) b\/(.*)$/.exec(line)
      files.push({ name: m ? m[2]! : line.slice(11), header: line, added: 0, removed: 0, lines: [] })
      continue
    }
    const f = files[files.length - 1]
    if (!f) continue
    if (line === "" && f.lines.length === 0) continue
    f.lines.push(line)
    if (line.startsWith("+++ ") || line.startsWith("--- ")) continue
    if (line.startsWith("+")) f.added++
    else if (line.startsWith("-")) f.removed++
  }
  return files
}

const KIND = (l: string) =>
  l.startsWith("@@") ? "is-hunk"
    : l.startsWith("+++") || l.startsWith("---") || l.startsWith("diff --git ") ? "is-meta"
      : l.startsWith("+") ? "is-add" : l.startsWith("-") ? "is-del" : ""

// DiffView shows one collapsible block per file; the drawer itself never scrolls sideways.
export function DiffView({ diff, truncated, reason, error }: { diff?: string; truncated?: boolean; reason?: string; error?: string }) {
  if (error) return <p role="alert">{error}</p>
  const files = splitDiff(diff ?? "")
  if (!files.length) return <p className="board-muted">{reason || "No code changes yet."}</p>
  const open = files.length <= 5
  return <>
    {truncated && <p className="diff-note" role="status">The diff is long; only the first part is shown.</p>}
    <div className="diff-list">{files.map(f => <details key={f.name + f.header} className="diff-file" open={open}>
      <summary>
        <ChevronDown className="size-3.5 shrink-0" />
        <span className="diff-name" title={f.name}>{f.name}</span>
        {!!f.added && <span className="diff-plus">+{f.added}</span>}
        {!!f.removed && <span className="diff-minus">−{f.removed}</span>}
      </summary>
      <pre className="diff-body">{f.lines.map((l, i) => <span key={i} className={KIND(l)}>{l || " "}</span>)}</pre>
    </details>)}</div>
  </>
}

// TicketChanges fetches the diff only while it is mounted, i.e. while Changes is open.
export function TicketChanges({ dir, task }: { dir: string; task: Task }) {
  const done = task.status === "done" || task.status === "closed"
  const d = usePoll(() => api<TicketDiff>(`/api/tasks/${enc(task.id)}/diff?dir=${enc(dir)}`), done ? 3_600_000 : 5000, `${dir}|${task.id}|${task.status}`)
  return <DiffView diff={d.data?.diff} truncated={d.data?.truncated} reason={d.data?.reason} error={d.error?.message} />
}
