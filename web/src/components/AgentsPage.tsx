import { useEffect, useState } from "react"
import Markdown from "react-markdown"
import { ArrowLeft, Bot, Copy, Eye, Pencil, Plus, Save, Trash2 } from "lucide-react"
import { api, send } from "@/api"
import { usePoll } from "@/hooks/usePoll"
import { enc } from "@/hooks/useRoute"
import { Button } from "@/components/ui/button"
import { contextList, contextText, editableKey, modelsIn, readOnlySource, roleTemplate, usedBySummary, withContext } from "@/lib/roles"
import { useAppState } from "@/state"
import type { Role, RoutingTier, RoutingView } from "@/types"
import { PaneHeader } from "@/components/PaneChrome"
import { ContextPicker, type LibraryItem } from "@/components/ContextPicker"

// TierInfo shows which candidate a tier picks now and why. Effort belongs to each candidate in routing.yaml, not to the role.
function TierInfo({ tier }: { tier?: RoutingTier }) {
  const picked = tier?.candidates.find(c => c.selected)
  return <div className="px-3 text-[11.5px] text-muted-foreground">
    <p>Used by: {tier?.usedBy.length ? tier.usedBy.join(", ") : "nothing yet"}. Harness, model and effort come from the tier's candidates in routing.yaml, tried in order.</p>
    <p>Now: {picked ? <span className="font-medium text-foreground">{picked.ref}</span> : "no candidate"}{tier?.reason && ` · ${tier.reason}`}</p>
    <a href="#/routing" className="underline">Edit tiers on the Routing page</a>
  </div>
}

// AgentsPage edits the agent roles the board and the workflows use: a fixed harness and model or a routing tier, and instructions. A tier role takes no effort here; its candidate in routing.yaml sets it.
// Model and effort apply to panes started after the save; running panes keep theirs. A tier takes its harness and model from routing.yaml at each dispatch.
export function AgentsPage({ dir, onDirty }: { dir: string; onDirty?: (dirty: boolean) => void }) {
  const path = "/api/roles?dir=" + enc(dir)
  const poll = usePoll(() => api<Role[]>(path), 2000, dir)
  const routing = usePoll(() => api<RoutingView>("/api/routing?dir=" + enc(dir)), 10000, dir)
  const library = usePoll<{skills: LibraryItem[]; servers: LibraryItem[]}>(() => api("/api/library"), 10000)
  // Only repo library skills can be picked; native skills are read-only here. tagent is built in.
  const librarySkills = (library.data?.skills ?? []).filter(s => s.source === "library")
  const libraryServers: LibraryItem[] = [{ name: "tagent", source: "built-in", approved: true }, ...(library.data?.servers ?? [])]
  const { state } = useAppState()
  const roles = poll.data ?? []
  const [draft, setDraft] = useState<Role>()
  const [preview, setPreview] = useState(false)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState("")
  const saved = roles.find(r => r.name === draft?.name)
  const panes = saved?.panes ?? []
  const dirty = !!draft && !!saved && editableKey(draft) !== editableKey(saved)
  useEffect(() => { onDirty?.(dirty); return () => onDirty?.(false) }, [dirty, onDirty])
  const tierNames = [...new Set([...(routing.data?.tiers.map(t => t.name) ?? []), ...(draft?.tier ? [draft.tier] : [])])]
  const readOnly = !draft || readOnlySource(draft.source)
  const copyable = !!draft && (readOnlySource(draft.source) || draft.source === "global")

  function open(r?: Role) {
    if (dirty && !confirm("Discard unsaved agent changes?")) return
    setDraft(r && { ...r }); setPreview(false); setError("")
  }
  async function mutate(method: string, body: object) {
    setBusy(true); setError("")
    try { await send(method, path, body); poll.reload(); return true }
    catch (e) { setError((e as Error).message); return false }
    finally { setBusy(false) }
  }
  async function save(body: Role) {
    if (await mutate("POST", withContext(body))) setDraft({ ...body })
  }
  function chooseTier(tier: string) {
    if (draft) setDraft({ ...draft, tier, harness: "", model: "", effort: "", skills: undefined, mcp: undefined, tools: [], allow: [], deny: [] })
  }
  function chooseFixed(model: string) {
    if (!draft) return
    setDraft(draft.tier ? { ...draft, tier: undefined, harness: "claude", model, effort: keepEffort("claude", draft.effort) } : { ...draft, model })
  }
  function create() {
    const name = prompt("Agent name (letters, numbers, - or _)")
    if (!name) return
    if (roles.some(r => r.name === name)) { setError(`Agent ${name} already exists`); return }
    void mutate("POST", { name, harness: "claude", instructions: roleTemplate(name) }).then(ok => {
      if (ok) setDraft({ name, harness: "claude", model: "", effort: "", source: "repo", path: "", instructions: roleTemplate(name), running: 0, panes: [], usedBy: null })
    })
  }
  // A tier's fixed alternative is Claude. Claude's model list never falls back to other harnesses' ids.
  // Effort is per harness, from its served list; a tier role takes none here (its candidates in routing.yaml do).
  const keepEffort = (h: string, effort: string) => (state?.efforts?.[h] ?? []).includes(effort) ? effort : ""
  const fixedHarness = draft?.tier ? "claude" : draft?.harness ?? ""
  const listed = state?.models?.[fixedHarness] ?? []
  const models = [...new Set([...(listed.length || fixedHarness === "claude" ? listed : modelsIn(roles)), ...(draft?.model ? [draft.model] : [])])]
  const levels = draft ? state?.efforts?.[draft.harness] ?? [] : []
  const fieldClass = "w-full rounded border bg-background p-2 text-sm disabled:opacity-60"

  return <section className="flex h-full min-h-0 flex-col overflow-hidden rounded-lg border bg-card">
    <PaneHeader className="h-10 shrink-0 gap-2 border-b px-3">
      {draft && <Button variant="ghost" size="icon-xs" className="md:hidden" aria-label="Back to agents" onClick={() => open(undefined)}><ArrowLeft /></Button>}
      <Bot className="size-4 text-indigo-600" /><h2 className="text-[13px] font-semibold">Agents</h2>
      <Button size="xs" variant="outline" className="ml-auto" disabled={busy} onClick={create}><Plus />New</Button>
    </PaneHeader>
    <div className="flex min-h-0 flex-1">
      <nav aria-label="Agent list" className={`min-h-0 w-full shrink-0 overflow-auto border-r md:w-60 ${draft ? "hidden md:block" : ""}`}>
        {poll.error ? <p role="alert" className="p-3 text-sm">Couldn't load agents. {poll.error.message}</p> : !poll.data ? <p className="p-3 text-sm text-muted-foreground">Loading…</p> : !roles.length ? <p className="p-3 text-sm text-muted-foreground">No agents yet.</p> : null}
        {roles.map(r => <button key={r.source + r.name} onClick={() => open(r)} aria-current={draft?.name === r.name}
          className={`block w-full border-b px-3 py-2 text-left hover:bg-accent ${draft?.name === r.name ? "bg-accent" : ""}`}>
          <div className="flex items-center gap-1.5 text-[13px] font-medium">{r.name}<span className="text-[10.5px] font-normal text-muted-foreground">{r.source === "global" ? "global" : "local"}</span>{r.running > 0 && <span className="ml-auto text-[11px] text-emerald-600">● {r.running}</span>}</div>
          <p className="truncate text-[11.5px] text-muted-foreground">{r.tier ? `tier ${r.tier}` : `${r.harness}${r.model ? ` · ${r.model}` : ""}`}</p>
          <p className="line-clamp-2 text-[11px] text-muted-foreground">{usedBySummary(r)}</p>
        </button>)}
      </nav>
      {!draft ? <div className="hidden flex-1 flex-col items-center justify-center gap-2 text-sm text-muted-foreground md:flex">Select an agent to edit its instructions, its harness and model, or its tier.<Button size="xs" variant="outline" disabled={busy} onClick={create}><Plus />New agent</Button></div> :
        <div className="flex min-h-0 min-w-0 flex-1 flex-col overflow-auto">
          <div className="flex shrink-0 flex-wrap items-center gap-2 border-b px-3 py-1.5">
            <h3 className="mr-auto truncate text-[13px] font-semibold">{draft.name}{dirty && <span className="ml-1 text-amber-600">•</span>}<span className="ml-2 text-[11px] font-normal text-muted-foreground">{draft.source === "global" ? "global" : "local"}{draft.path ? ` · ${draft.path}` : ""}</span></h3>
            {copyable && <Button size="xs" variant="outline" disabled={busy} onClick={() => void save({ ...draft, source: "repo", path: "" })}><Copy />Copy to repo</Button>}
            {!readOnly && <>
                <Button size="xs" variant="outline" disabled={busy || !dirty} onClick={() => void save(draft)}><Save />Save</Button>
                {draft.source !== "global" && <Button size="xs" variant="ghost" aria-label="Delete agent" disabled={busy} onClick={() => { if (confirm(draft.path ? `Delete ${draft.name}? Its instruction file ${draft.path} is removed too.` : `Delete ${draft.name} from board.yaml?`)) void mutate("DELETE", { name: draft.name }).then(ok => { if (ok) setDraft(undefined) }) }}><Trash2 /></Button>}
              </>}
          </div>
          {error && <p role="alert" className="shrink-0 whitespace-pre-wrap border-b bg-destructive/5 px-3 py-1.5 text-xs text-destructive">{error}</p>}
          {copyable && <p className="border-b px-3 py-1.5 text-xs text-muted-foreground">{draft.source === "legacy" ? `Legacy harness file (${draft.path}): read-only here. Copy it to .tasks/agents to change it.` : `Global agent (${draft.path}): instruction edits apply in every repo. Harness, model, effort and tier are saved to this repo's board.yaml. Copy it to the repo to change it here only.`}</p>}
          <div className="grid gap-3 p-3 sm:grid-cols-3">
            {!draft.tier && <label className="text-[12px] font-medium">Harness
              <select aria-label="Harness" className={fieldClass} disabled={readOnly} value={draft.harness} onChange={e => setDraft({ ...draft, harness: e.target.value, model: "", effort: keepEffort(e.target.value, draft.effort) })}>
                {(state?.harnesses ?? []).map(h => <option key={h} value={h}>{h}</option>)}
              </select></label>}
            <label className="text-[12px] font-medium">Model
              <select aria-label="Model" className={fieldClass} disabled={readOnly} value={draft.tier ? `tier:${draft.tier}` : draft.model}
                onChange={e => e.target.value.startsWith("tier:") ? chooseTier(e.target.value.slice(5)) : chooseFixed(e.target.value)}>
                {tierNames.length > 0 && <optgroup label="Tier">{tierNames.map(t => <option key={t} value={`tier:${t}`}>{t}</option>)}</optgroup>}
                <optgroup label="Fixed">
                  <option value="">default</option>
                  {!listed.length ? (draft.model ? <option value={draft.model}>fixed model</option> : null) : models.map(m => <option key={m} value={m}>{m}</option>)}
                </optgroup>
              </select>
              {!draft.tier && !listed.length && <><input aria-label="Model name" list="agent-models" className={`${fieldClass} mt-1`} disabled={readOnly} value={draft.model} placeholder="default" onChange={e => setDraft({ ...draft, model: e.target.value })} />
                <datalist id="agent-models">{models.map(m => <option key={m} value={m} />)}</datalist></>}</label>
            {!draft.tier && <label className="text-[12px] font-medium">Effort
              <select aria-label="Effort" className={fieldClass} disabled={readOnly || !levels.length} value={draft.effort} onChange={e => setDraft({ ...draft, effort: e.target.value })}>
                <option value="">default</option>
                {levels.map(l => <option key={l} value={l}>{l}</option>)}
              </select></label>}
          </div>
          {draft.tier ? <TierInfo tier={routing.data?.tiers.find(t => t.name === draft.tier)} /> : <p className="px-3 text-[11.5px] text-muted-foreground">Model and effort apply to new panes only. Used by: {usedBySummary(draft)}.</p>}
          <div className="grid gap-3 p-3 sm:grid-cols-3">
            {library.error && <p role="alert" className="text-[11.5px] text-destructive sm:col-span-3">Couldn't load the library: {library.error.message}. Other fields still save.</p>}
            <ContextPicker label="Skills" items={librarySkills} value={draft.skills} disabled={readOnly || !!draft.tier}
              note={draft.harness === "claude" ? "Claude loads only these skills. Bundled skills stay on, and a skill added after launch is not switched off. None turns off every skill." : draft.harness === "codex" ? "Codex gets these through its own CODEX_HOME at launch." : undefined}
              onChange={skills => setDraft({ ...draft, skills })} />
            <ContextPicker label="MCP servers" items={libraryServers} value={draft.mcp} disabled={readOnly || !!draft.tier}
              locked={draft.harness === "pi" ? "Pi cannot select MCP servers one by one: use the harness default or none." : undefined}
              note={draft.harness === "pi" ? undefined : "Unapproved servers stop the launch until you approve them in Settings."}
              onChange={mcp => setDraft({ ...draft, mcp })} />
            {([["Allowed tools", "tools"], ["Always allowed", "allow"], ["Denied tools", "deny"]] as const).map(([label, key]) =>
              <label key={key} className="text-[12px] font-medium">{label}
                <input aria-label={label} key={key + draft.source + draft.name + (draft.tier ?? "")} className={fieldClass} disabled={readOnly || !!draft.tier} placeholder="comma-separated"
                  defaultValue={contextText(draft[key], false)} onChange={e => setDraft({ ...draft, [key]: contextList(e.target.value, false) })} /></label>)}
            <p className="text-[11.5px] text-muted-foreground sm:col-span-3">Context applies to new panes only. Combinations a harness cannot express (an MCP list on pi, allow on pi) are rejected on save.</p>
          </div>
          <div className="px-3 pt-2 text-[12px]">
            <span className="font-medium">Live panes ({panes.length})</span>
            <ul className="mt-1 space-y-0.5">{panes.map(p => <li key={p.pane}><a className="underline" title={p.pane} href={`#/agent/${enc(p.pane)}`}>{p.name || p.pane} · {p.status}</a></li>)}</ul>
          </div>
          <div className="flex min-h-0 flex-1 flex-col p-3">
            <div className="mb-1 flex items-center gap-2 text-[12px] font-medium">
              Instructions
              <Button size="xs" variant="ghost" className="ml-auto" onClick={() => setPreview(!preview)} aria-label={preview ? "Edit instructions" : "Preview instructions"}>{preview ? <><Pencil />Edit</> : <><Eye />Preview</>}</Button>
            </div>
            {preview
              ? <div className="min-h-40 flex-1 space-y-2 overflow-auto rounded border p-3 text-sm [&_code]:font-mono [&_pre]:overflow-auto [&_pre]:rounded [&_pre]:bg-muted [&_pre]:p-2"><Markdown skipHtml>{draft.instructions}</Markdown></div>
              : <textarea aria-label="Instructions" spellCheck={false} disabled={readOnly} value={draft.instructions} onChange={e => setDraft({ ...draft, instructions: e.target.value })}
                className="min-h-40 flex-1 resize-none rounded border bg-background p-3 font-mono text-[12px] leading-5 outline-none disabled:opacity-60" />}
          </div>
        </div>}
    </div>
  </section>
}
