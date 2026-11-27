import { useEffect, useState } from "react"
import { toast } from "sonner"
import { api, post } from "@/api"
import { Button } from "@/components/ui/button"
import { Dialog, DialogContent, DialogDescription, DialogTitle } from "@/components/ui/dialog"

export interface ImportCandidate {
  kind: "skill" | "mcp"
  name: string
  source: string
  exists: boolean
  error?: string
  note?: string
  command?: string
}

// LibraryImportDialog lists what this machine has for one library kind and copies the ticked
// items into the repo library. Names already in the library stay unticked unless Replace is on,
// and an MCP server comes in unapproved. The body mounts only while open, so each open rescans.
export function LibraryImportDialog({ kind, open, onOpenChange, onImported }: {
  kind: "skill" | "mcp"
  open: boolean
  onOpenChange: (open: boolean) => void
  onImported: () => void
}) {
  return <Dialog open={open} onOpenChange={onOpenChange}>
    <DialogContent className="sm:max-w-lg">
      {open && <ImportBody kind={kind} onOpenChange={onOpenChange} onImported={onImported} />}
    </DialogContent>
  </Dialog>
}

function ImportBody({ kind, onOpenChange, onImported }: { kind: "skill" | "mcp"; onOpenChange: (open: boolean) => void; onImported: () => void }) {
  const [rows, setRows] = useState<ImportCandidate[]>()
  const [warnings, setWarnings] = useState<string[]>([])
  const [picked, setPicked] = useState<string[]>([])
  const [replace, setReplace] = useState(false)
  const [error, setError] = useState("")
  const [busy, setBusy] = useState(false)
  useEffect(() => {
    api<{ candidates: ImportCandidate[]; warnings: string[] }>("/api/library/import").then(
      r => { setRows(r.candidates.filter(c => c.kind === kind)); setWarnings(r.warnings ?? []) },
      (e: Error) => setError(e.message),
    )
  }, [kind])
  const id = (c: ImportCandidate) => `${c.kind}:${c.name}`
  const selectable = (c: ImportCandidate) => !c.error && (!c.exists || replace)
  const chosen = (rows ?? []).filter(c => picked.includes(id(c)) && selectable(c))
  const importChosen = async () => {
    const replaced = chosen.filter(c => c.exists)
    if (replaced.length && !confirm(`Replace ${replaced.map(c => c.name).join(", ")} in the library?`)) return
    setBusy(true); setError("")
    try {
      const r = await post<{ results: { name: string; status: string; error?: string }[] }>("/api/library/import",
        { items: chosen.map(c => ({ kind: c.kind, name: c.name })), replace })
      const failed = r.results.filter(x => x.status === "error")
      if (failed.length) toast.error(failed.map(x => `${x.name}: ${x.error}`).join("; "))
      else toast.success(`Imported ${r.results.length} ${kind === "skill" ? "skill" : "MCP server"}${r.results.length === 1 ? "" : "s"}`)
      onImported()
      if (!failed.length) onOpenChange(false)
    } catch (e) {
      setError((e as Error).message)
    } finally {
      setBusy(false)
    }
  }
  const title = kind === "skill" ? "Import skills" : "Import MCP servers"
  return <>
      <DialogTitle>{title}</DialogTitle>
      <DialogDescription className="board-muted">
        {kind === "skill"
          ? "Copies the skill folder into this repo's library. Your own copy in ~/.claude or ~/.codex is not changed."
          : "Copies the server definition into this repo's library. Env values are not copied: each becomes a ${NAME} reference you export before launch. An imported server stays unapproved until you approve it."}
      </DialogDescription>
      {error && <p role="alert" className="text-[12.5px] text-destructive">{error}</p>}
      {warnings.map(w => <p key={w} className="text-[12px] text-amber-700">{w}</p>)}
      <div aria-label="Candidates" className="flex max-h-72 flex-col overflow-auto rounded-lg border">
        {!rows && !error && <p className="px-3 py-2 text-[12.5px] text-muted-foreground">Scanning…</p>}
        {rows?.length === 0 && <p className="px-3 py-2 text-[12.5px] text-muted-foreground">Nothing to import on this machine.</p>}
        {rows?.map(c => <label key={id(c)} className="flex items-start gap-2 border-b px-3 py-2 text-[12.5px] last:border-b-0">
          <input type="checkbox" className="mt-0.5" aria-label={c.name} disabled={!selectable(c)} checked={picked.includes(id(c))}
            onChange={e => setPicked(p => e.target.checked ? [...p, id(c)] : p.filter(x => x !== id(c)))} />
          <span className="min-w-0 flex-1">
            <span className="font-medium">{c.name}</span> <span className="text-muted-foreground">{c.source}</span>
            {c.error ? <span className="block text-destructive">{c.error}</span>
              : c.exists ? <span className="block text-amber-700">Already in the library{replace ? ", will be replaced" : ""}</span>
              : <span className="block text-muted-foreground">New</span>}
            {c.command && <span className="block truncate text-[11.5px] text-muted-foreground">{c.command}</span>}
            {c.note && <span className="block text-[11.5px] text-muted-foreground">{c.note}</span>}
          </span>
        </label>)}
      </div>
      <label className="flex items-center gap-2 text-[12.5px]">
        <input type="checkbox" aria-label="Replace existing" checked={replace} onChange={e => setReplace(e.target.checked)} />
        Replace entries with the same name
      </label>
      <div className="flex justify-end gap-2">
        <Button variant="outline" onClick={() => onOpenChange(false)}>Cancel</Button>
        <Button disabled={busy || chosen.length === 0} onClick={() => void importChosen()}>Import {chosen.length || ""}</Button>
      </div>
  </>
}
