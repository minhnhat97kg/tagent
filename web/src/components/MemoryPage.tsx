import { useEffect, useLayoutEffect, useMemo, useRef, useState, type ChangeEvent } from 'react'
import ReactMarkdown from 'react-markdown'
import remarkGfm from 'remark-gfm'
import { ArrowLeft, FileText, Network, Plus, Trash2 } from 'lucide-react'
import { api } from '@/api'
import { Button } from '@/components/ui/button'
import { FlowCanvas } from '@/components/FlowCanvas'
import { PaneHeader } from '@/components/PaneChrome'
import { layoutGraph } from '@/lib/graphLayout'

// Node content is untrusted: it is shown as text or Markdown (react-markdown escapes raw HTML), never run or injected.
type NodeT = { id: string; label: string; kind: string; lang?: string; content?: string; ref?: string; tags?: string[]; rev?: number }
type Hit = { scope: string; node: NodeT; broken_ref?: boolean; truncated?: boolean }
type Link = { id: string; from: string; to: string; label: string }
type Data = { nodes: Hit[]; links: Link[] }
type Draft = { label: string; kind: string; lang: string; tags: string; body: string }
type Picker = { start: number; q: string }

const KINDS = [['text', 'Markdown'], ['code', 'Code'], ['json', 'JSON'], ['yaml', 'YAML'], ['url', 'URL'], ['file', 'Repository file'], ['image', 'Image']] as const
const SMALL = 560 // narrower than this, the pane shows the list or the page, not both

// The backend stores a url in content and a file or image in ref; "markdown" is the CLI's name for "text".
const isRef = (kind: string) => kind === 'file' || kind === 'image'
const isProse = (kind: string) => kind === 'text' || kind === 'markdown'
const isCode = (kind: string) => kind === 'code' || kind === 'json' || kind === 'yaml'
const bodyOf = (n: NodeT) => (isRef(n.kind) ? n.ref || '' : n.content || '')
const blobUrl = (base: string, id: string) => `${base}&id=${encodeURIComponent(id)}&blob=1`
const draftOf = (n?: NodeT): Draft => (n
  ? { label: n.label, kind: n.kind, lang: n.lang ?? '', tags: (n.tags ?? []).join(', '), body: bodyOf(n) }
  : { label: '', kind: 'text', lang: '', tags: '', body: '' })
const parseTags = (s: string) => s.split(',').map(t => t.trim()).filter(Boolean)
const safeUrl = (value?: string) => {
  try {
    const url = new URL(value || '')
    return ['http:', 'https:'].includes(url.protocol) ? url.href : undefined
  } catch {
    return undefined
  }
}
// titleFrom names an untitled draft: the first content line, a file's name, or a URL's host.
const titleFrom = (d: Draft) => {
  const body = d.body.trim()
  if (!body) return ''
  if (d.kind === 'url') return safeUrl(body) ? new URL(body).host : body.slice(0, 80)
  if (isRef(d.kind)) return body.split(/[\\/]/).filter(Boolean).pop()?.slice(0, 80) ?? ''
  return (body.split('\n').find(l => l.trim()) ?? '').replace(/^[#>\-*\s]+/, '').trim().slice(0, 80)
}
const message = (e: unknown) => (e instanceof Error ? e.message : 'unknown error')

export function MemoryPage({ dir, compact }: { dir: string; compact?: boolean }) {
  const [scope, setScope] = useState('repo')
  const [data, setData] = useState<Data>({ nodes: [], links: [] })
  const [loadError, setLoadError] = useState('')
  const [error, setError] = useState('')
  const [query, setQuery] = useState('')
  const [tag, setTag] = useState('')
  const [selectedId, setSelectedId] = useState('') // '' with open = a new, unsaved node
  const [open, setOpen] = useState(false)
  const [mode, setMode] = useState<'page' | 'graph'>('page')
  const [draft, setDraft] = useState<Draft>(draftOf())
  const [preview, setPreview] = useState(false)
  const [picker, setPicker] = useState<Picker | null>(null)
  const [linkLabel, setLinkLabel] = useState('links to')
  const [small, setSmall] = useState(false)
  const root = useRef<HTMLElement>(null)

  const base = `/api/memory?scope=${scope}&dir=${encodeURIComponent(dir)}`
  const nodes = data.nodes
  const byId = useMemo(() => new Map(nodes.map(h => [h.node.id, h.node])), [nodes])
  const selected = selectedId ? byId.get(selectedId) : undefined
  const dirty = JSON.stringify(draft) !== JSON.stringify(draftOf(selected))
  const tags = useMemo(() => [...new Set(nodes.flatMap(h => h.node.tags ?? []))].sort(), [nodes])
  const needle = query.trim().toLowerCase()
  const visible = useMemo(() => nodes.filter(h => (!tag || h.node.tags?.includes(tag))
    && (!needle || [h.node.label, h.node.content, h.node.ref, ...(h.node.tags ?? [])].some(s => s?.toLowerCase().includes(needle)))), [nodes, tag, needle])
  const outgoing = data.links.filter(l => selectedId && l.from === selectedId)
  const incoming = data.links.filter(l => selectedId && l.to === selectedId)

  // The list carries 2 KB previews. A node opened or saved in full is remembered by id and rev, so a reload keeps its full text.
  const full = useRef(new Map<string, Hit>())
  const load = () => api<Data>(base)
    .then(d => {
      setData({ ...d, nodes: d.nodes.map(h => { const f = full.current.get(h.node.id); return h.truncated && f && f.node.rev === h.node.rev ? f : h }) })
      setLoadError('')
    })
    .catch(e => setLoadError(`Could not load memory: ${message(e)}`))
  useEffect(() => { void load() }, [scope, dir]) // eslint-disable-line react-hooks/exhaustive-deps

  // Size tier follows the pane's width, so a narrow pane shows the list or the page, and a wide one both.
  useLayoutEffect(() => {
    const el = root.current
    if (!el) return
    const measure = () => { if (el.clientWidth > 0) setSmall(el.clientWidth < SMALL) } // a hidden pane measures 0: keep the last tier
    measure()
    if (typeof ResizeObserver === 'undefined') return
    const ro = new ResizeObserver(measure)
    ro.observe(el)
    return () => ro.disconnect()
  }, [])

  // go opens a node (or a new one when id is ''), asking first if the draft has unsaved edits.
  const go = (id: string) => {
    if (dirty && !window.confirm('Discard unsaved changes?')) return
    setSelectedId(id)
    setDraft(draftOf(id ? byId.get(id) : undefined))
    setPreview(false)
    setPicker(null)
    setError('')
    setOpen(true)
    setMode('page')
    const hit = id ? nodes.find(h => h.node.id === id) : undefined
    if (hit?.truncated) {
      api<Hit>(`${base}&id=${encodeURIComponent(id)}`).then(f => {
        full.current.set(id, f)
        setData(d => ({ ...d, nodes: d.nodes.map(h => (h.node.id === id ? f : h)) }))
        setDraft(draftOf(f.node))
      }).catch(e => setError(`Could not load the full content: ${message(e)}`))
    }
  }

  const close = () => {
    if (dirty && !window.confirm('Discard unsaved changes?')) return
    setOpen(false)
  }

  const save = async () => {
    const label = draft.label.trim() || titleFrom(draft)
    if (!label) return setError('Add a title or some content before saving.')
    if (selectedId && nodes.find(h => h.node.id === selectedId)?.truncated) return setError('The full content is still loading. Try again in a moment.') // saving a preview would cut the stored text
    const ref = isRef(draft.kind)
    const keepImage = draft.kind === 'image' && !!selectedId // an image's source cannot change, so send no ref
    const node = { label, kind: draft.kind, lang: draft.lang.trim(), tags: parseTags(draft.tags), content: ref ? '' : draft.body, ref: ref && !keepImage ? draft.body : '' }
    try {
      const saved = await api<NodeT>(base, { method: 'POST', body: JSON.stringify({ id: selectedId || undefined, node }) })
      full.current.set(saved.id, { scope, node: saved })
      setSelectedId(saved.id)
      setDraft(draftOf(saved))
      setError('')
      await load()
    } catch (e) {
      setError(`Not saved: ${message(e)}`) // the draft stays so nothing is lost
    }
  }

  const remove = async (id: string, kind: 'node' | 'link') => {
    if (!window.confirm(`Delete this ${kind}?`)) return
    try {
      await api(`${base}&id=${encodeURIComponent(id)}&kind=${kind}`, { method: 'DELETE' })
      if (kind === 'node' && id === selectedId) go('')
      setError('')
      await load()
    } catch (e) {
      setError(`Not deleted: ${message(e)}`)
    }
  }

  const link = async (from: string, to: string, label: string) => {
    try {
      await api(base, { method: 'POST', body: JSON.stringify({ id: 'link', from, to, label }) })
      setError('')
      await load()
    } catch (e) {
      setError(`Link not saved: ${message(e)}`)
    }
  }

  // [[ opens a picker for the text typed after it; picking a node writes [[label]] and links it.
  const onBody = (e: ChangeEvent<HTMLTextAreaElement>) => {
    const value = e.target.value, at = e.target.selectionStart
    setDraft(d => ({ ...d, body: value }))
    const start = value.lastIndexOf('[[', at - 1)
    const typed = start >= 0 ? value.slice(start + 2, at) : ''
    setPicker(start >= 0 && !typed.includes(']]') && !typed.includes('\n') ? { start, q: typed } : null)
  }
  const pick = (target: NodeT) => {
    if (!picker) return
    const { start, q } = picker
    setDraft(d => ({ ...d, body: `${d.body.slice(0, start)}[[${target.label}]]${d.body.slice(start + 2 + q.length)}` }))
    setPicker(null)
    if (selectedId) void link(selectedId, target.id, linkLabel.trim() || 'links to')
    else setError('Save this node first, then link it.')
  }
  const pickable = picker ? nodes.filter(h => h.node.id !== selectedId && h.node.label.toLowerCase().includes(picker.q.toLowerCase())).slice(0, 6) : []

  // The graph draws the same filtered set as the list, so search and tags narrow both views.
  const graph = useMemo(() => {
    const ids = new Set(visible.map(h => h.node.id))
    return layoutGraph(
      visible.map(h => ({ id: h.node.id, kind: 'status' as const, title: h.node.label, chip: h.node.kind, note: h.broken_ref ? 'Broken file' : undefined })),
      data.links.filter(l => ids.has(l.from) && ids.has(l.to)).map(l => ({ from: l.from, to: l.to, label: l.label })),
    )
  }, [visible, data.links])
  const filters = <>
    <input aria-label="Search memory" value={query} onChange={e => setQuery(e.target.value)} placeholder="Search nodes" className="rounded border bg-transparent px-2 py-1" />
    {tags.length > 0 && <div className="flex flex-wrap gap-1" aria-label="Filter by tag">
      {tags.map(t => <button key={t} aria-pressed={tag === t} onClick={() => setTag(tag === t ? '' : t)} className={`rounded border px-1.5 text-xs ${tag === t ? 'bg-muted' : ''}`}>#{t}</button>)}
    </div>}
  </>

  const showList = !small || !open
  const showPage = !small || open
  const pad = compact ? 'p-2' : 'p-3'
  const brokenNow = nodes.find(h => h.node.id === selectedId)?.broken_ref

  return <section ref={root} className={`flex h-full min-h-0 min-w-0 flex-col gap-2 ${pad} text-sm`}>
    <PaneHeader className="flex-wrap gap-2">
      <h1 className="text-base font-semibold">Memory</h1>
      <select aria-label="Scope" value={scope} onChange={e => { setScope(e.target.value); go('') }} className="rounded border bg-transparent px-2 py-1">
        <option value="repo">Repository</option>
        <option value="shared">Shared</option>
      </select>
      <div role="tablist" aria-label="View" className="flex rounded border">
        <button role="tab" aria-selected={mode === 'page'} className={`px-2 py-1 ${mode === 'page' ? 'bg-muted' : ''}`} onClick={() => setMode('page')}><FileText className="inline size-4" /> Page</button>
        <button role="tab" aria-selected={mode === 'graph'} className={`px-2 py-1 ${mode === 'graph' ? 'bg-muted' : ''}`} onClick={() => setMode('graph')}><Network className="inline size-4" /> Graph</button>
      </div>
      <Button size="sm" className="ml-auto" onClick={() => go('')}><Plus /> New</Button>
    </PaneHeader>
    {loadError && <p role="alert" className="text-destructive">{loadError}</p>}

    {mode === 'graph' ? <div className="flex min-h-72 flex-1 flex-col gap-2">
      {nodes.length === 0
        ? !loadError && <p className="p-4 text-muted-foreground">The graph is empty. Add a node with New, or run <code>tagent memory add-node</code>.</p>
        : <>
          {filters}
          {visible.length === 0 ? <p className="p-4 text-muted-foreground">No nodes match.</p>
            : <div className="flex min-h-0 flex-1 flex-col"><FlowCanvas graph={graph} active={selectedId} onSelect={id => go(id)} /></div>}
        </>}
    </div> : <div className={`grid min-h-0 flex-1 gap-3 ${small ? 'grid-cols-1' : 'grid-cols-[minmax(160px,220px)_minmax(0,1fr)]'}`}>
      {showList && <aside className="flex min-h-0 min-w-0 flex-col gap-2">
        {filters}
        <ul className="min-h-0 flex-1 space-y-0.5 overflow-y-auto">
          {visible.map(h => <li key={h.node.id}>
            <button onClick={() => go(h.node.id)} aria-current={h.node.id === selectedId} className={`flex w-full min-w-0 items-center gap-1 rounded px-2 py-1 text-left ${h.node.id === selectedId ? 'bg-muted' : 'hover:bg-muted/50'}`}>
              <span className="truncate">{h.node.label || 'Untitled'}</span>
              {h.broken_ref && <span role="img" aria-label="Broken file reference" className="ml-auto text-destructive">!</span>}
            </button>
          </li>)}
          {visible.length === 0 && <li className="px-2 text-muted-foreground">{nodes.length === 0 ? 'Empty' : 'No nodes match.'}</li>}
        </ul>
      </aside>}

      {showPage && <article className="flex min-h-0 min-w-0 flex-col gap-3 overflow-y-auto">
        {!open ? (nodes.length === 0
          ? <div className="m-auto max-w-md space-y-2 p-6 text-center text-muted-foreground">
            <p className="font-medium text-foreground">No memory nodes in this scope yet.</p>
            <p>Click New to write one, or add one from a terminal with <code>tagent memory add-node</code>.</p>
          </div>
          : <p className="m-auto text-muted-foreground">Select a node, or click New.</p>) : <>
          <div className="flex items-center gap-2">
            {small && <Button variant="ghost" size="sm" onClick={close}><ArrowLeft /> Back</Button>}
            <Button size="sm" onClick={() => void save()}>Save</Button>
            {selectedId ? <Button variant="ghost" size="sm" aria-label="Delete node" className="ml-auto text-destructive" onClick={() => void remove(selectedId, 'node')}><Trash2 /> Delete</Button>
              : <Button variant="ghost" size="sm" className="ml-auto" onClick={() => go('')}>Discard</Button>}
          </div>
          {error && <p role="alert" className="text-destructive">{error}</p>}
          <input aria-label="Title" value={draft.label} onChange={e => setDraft({ ...draft, label: e.target.value })} placeholder="Untitled" className="w-full bg-transparent text-2xl font-semibold outline-none" />
          <dl className="grid grid-cols-[auto_minmax(0,1fr)] items-center gap-x-3 gap-y-1 text-muted-foreground">
            <dt>Kind</dt>
            <dd><select aria-label="Kind" disabled={!!selectedId} value={draft.kind} onChange={e => setDraft({ ...draft, kind: e.target.value })} className="rounded border bg-transparent px-2 py-0.5 text-foreground disabled:opacity-60">
              {KINDS.map(([v, l]) => <option key={v} value={v}>{l}</option>)}
              {!KINDS.some(([v]) => v === draft.kind) && <option value={draft.kind}>{draft.kind}</option>}
            </select></dd>
            <dt>Tags</dt>
            <dd><input aria-label="Tags" value={draft.tags} onChange={e => setDraft({ ...draft, tags: e.target.value })} placeholder="comma, separated" className="w-full rounded border bg-transparent px-2 py-0.5 text-foreground" /></dd>
            {(draft.kind === 'code') && <><dt>Language</dt><dd><input aria-label="Language" value={draft.lang} onChange={e => setDraft({ ...draft, lang: e.target.value })} placeholder="json, yaml…" className="w-full rounded border bg-transparent px-2 py-0.5 text-foreground" /></dd></>}
            {brokenNow && <><dt /><dd role="alert" className="text-destructive">Broken file reference: the file is missing.</dd></>}
          </dl>

          {isProse(draft.kind) && <div className="flex items-center gap-2 text-xs">
            <button className={`rounded border px-2 ${!preview ? 'bg-muted' : ''}`} onClick={() => setPreview(false)}>Edit</button>
            <button className={`rounded border px-2 ${preview ? 'bg-muted' : ''}`} onClick={() => setPreview(true)}>Preview</button>
            <span className="text-muted-foreground">Type [[ to link a node.</span>
          </div>}
          {(isProse(draft.kind) || isCode(draft.kind)) && !preview && <div className="relative">
            <textarea aria-label="Content" value={draft.body} onChange={onBody} rows={12} placeholder={isCode(draft.kind) ? 'Paste code, JSON or YAML' : 'Write in Markdown…'}
              className={`w-full rounded border bg-transparent p-2 ${isCode(draft.kind) ? 'font-mono' : ''}`} />
            {picker && <div role="listbox" aria-label="Link to node" className="absolute left-2 top-10 z-10 w-72 space-y-1 rounded border bg-background p-2 shadow">
              <input aria-label="Link label" value={linkLabel} onChange={e => setLinkLabel(e.target.value)} className="w-full rounded border bg-transparent px-2 py-0.5" />
              {pickable.map(h => <button key={h.node.id} role="option" aria-selected={false} onClick={() => pick(h.node)} className="block w-full truncate rounded px-2 py-0.5 text-left hover:bg-muted">{h.node.label}</button>)}
              {pickable.length === 0 && <p className="text-muted-foreground">No node matches “{picker.q}”.</p>}
            </div>}
          </div>}
          {isProse(draft.kind) && preview && <div className="prose prose-sm max-w-none break-words dark:prose-invert">
            <ReactMarkdown remarkPlugins={[remarkGfm]}>{draft.body || '_Empty_'}</ReactMarkdown>
          </div>}
          {isCode(draft.kind) && preview && <pre className="overflow-x-auto whitespace-pre-wrap break-words rounded bg-muted p-2 font-mono text-sm">{draft.body}</pre>}
          {(draft.kind === 'url' || draft.kind === 'file') && <input aria-label="Reference" value={draft.body} onChange={e => setDraft({ ...draft, body: e.target.value })} placeholder={draft.kind === 'url' ? 'https://…' : 'path/in/repository'} className="w-full rounded border bg-transparent p-2" />}
          {draft.kind === 'image' && <>
            <input aria-label="Image path" value={draft.body} disabled={!!selectedId} onChange={e => setDraft({ ...draft, body: e.target.value })} placeholder="Path to an image file" className="w-full rounded border bg-transparent p-2 disabled:opacity-60" />
            {selectedId && !brokenNow ? <img src={blobUrl(base, selectedId)} alt={draft.label} className="max-h-80 max-w-full rounded object-contain" />
              : safeUrl(draft.body) ? <img src={safeUrl(draft.body)} alt={draft.label} className="max-h-80 max-w-full rounded object-contain" /> : null}
          </>}
          {draft.kind === 'url' && safeUrl(draft.body) && <a href={safeUrl(draft.body)} target="_blank" rel="noreferrer" className="break-all text-primary underline">{draft.body}</a>}

          {selectedId && <section aria-label="Links" className="space-y-2 border-t pt-3">
            <h2 className="font-medium">Links</h2>
            {outgoing.length === 0 && <p className="text-muted-foreground">No outgoing links.</p>}
            {outgoing.map(l => <div key={l.id} className="flex items-center gap-2">
              <button className="text-primary underline" onClick={() => go(l.to)}>{byId.get(l.to)?.label ?? 'Missing node'}</button>
              <span className="text-muted-foreground">— {l.label}</span>
              <button aria-label={`Delete link ${l.label}`} className="ml-auto text-muted-foreground hover:text-destructive" onClick={() => void remove(l.id, 'link')}><Trash2 className="size-3.5" /></button>
            </div>)}
            <h2 className="pt-2 font-medium">Backlinks</h2>
            {incoming.length === 0 && <p className="text-muted-foreground">No backlinks.</p>}
            {incoming.map(l => <div key={l.id} className="flex items-center gap-2">
              <button className="text-primary underline" onClick={() => go(l.from)}>{byId.get(l.from)?.label ?? 'Missing node'}</button>
              <span className="text-muted-foreground">— {l.label}</span>
            </div>)}
          </section>}
        </>}
      </article>}
    </div>}
  </section>
}
