import { useState } from 'react'
import { Bell, X } from 'lucide-react'
import { Popover } from 'radix-ui'
import { act, post } from '@/api'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { KillDialog } from './KillDialog'
import { agentLabel } from '@/lib/status'
import type { Agent } from '@/types'
import type { Notice } from '@/lib/notifications'

// Blocked tickets are grouped by their board: the inbox spans every workspace.
const groupOf = (n: Notice) => 'agent' in n ? n.agent.project || n.agent.path.split('/').pop() || 'agents' : n.kind === 'config' ? 'Board' : n.dir.split('/').pop() || 'Tickets'
const TONE: Record<Notice['kind'], { dot: string; text: string }> = {
 waiting: { dot: 'bg-brand', text: 'text-brand-ink' },
 error: { dot: 'bg-destructive', text: 'text-destructive' },
 blocked: { dot: 'bg-amber-500', text: 'text-amber-700 dark:text-amber-400' },
 config: { dot: 'bg-destructive', text: 'text-destructive' },
}
const KIND: Record<Notice['kind'], string> = { waiting: 'Needs an answer', error: 'Agent error', blocked: 'Blocked ticket', config: 'Board problem' }

// Reply sends text to the waiting agent, or comments on the blocked ticket, without opening either.
function Reply({ n, dir, done }: { n: Notice; dir: string; done: () => void }) {
 const [text, setText] = useState('')
 const [busy, setBusy] = useState(false)
 const submit = async () => {
  const body = text.trim()
  if (!body) return
  setBusy(true)
  try {
   if (n.kind === 'config') return
   await act('agent' in n ? post('/api/pane/send', { pane: n.agent.pane, data: body }) : post('/api/tasks', { Dir: dir, Op: 'comment', ID: n.task.id, Text: n.role ? `@${n.role} ${body}` : body }))
   setText(''); done()
  } finally { setBusy(false) }
 }
 return <form className="mt-1.5 flex gap-1 pl-3" onSubmit={e => { e.preventDefault(); void submit() }}>
  <Input value={text} onChange={e => setText(e.target.value)} placeholder="Reply…" aria-label="Reply" className="h-7 flex-1 text-xs" />
  <Button size="xs" type="submit" disabled={busy || !text.trim()}>Send</Button>
 </form>
}

export function Notifications({ items, dir, onOpen, wide }: { wide?: boolean; items: Notice[]; dir: string; onOpen: (n: Notice) => void }) {
 const [open,setOpen] = useState(false)
 const [kill,setKill] = useState<Agent>()
 const [busy,setBusy] = useState<string>()
 const answer = async (id: string, body: object) => {
  setBusy(id)
  try { await act(post('/api/pane/answer', body)) } finally { setBusy(undefined) }
 }
 const go = (n: Notice) => { setOpen(false); onOpen(n) }
 // Asking for permission needs a click; the bell is the natural one.
 const onOpenChange = (v: boolean) => {
  setOpen(v)
  if (v && typeof Notification !== 'undefined' && Notification.permission === 'default') void Notification.requestPermission()
 }
  return <>
  <Popover.Root open={open} onOpenChange={onOpenChange}>
   <Popover.Trigger asChild><Button variant="ghost" size="icon-xs" className={`relative shrink-0 max-sm:size-9 ${wide ? "md:w-full md:justify-start md:px-1" : ""}`} aria-label="Needs you" title="Needs you" aria-haspopup="dialog"><Bell />{wide && <span className="max-md:hidden">Needs you</span>}{items.length > 0 && <span className={`absolute -top-1 ${wide ? 'right-1 top-1' : '-right-1'} min-w-3.5 rounded-full px-0.5 text-[9px] leading-3.5 text-white ${items.some(n => n.kind !== 'waiting') ? 'bg-destructive' : 'bg-brand'}`} aria-label={`${items.length} notifications`}>{items.length}</span>}</Button></Popover.Trigger>
   <Popover.Portal><Popover.Content align="end" sideOffset={8} className="notification-popover z-50 w-[360px] max-w-[calc(100vw-16px)] overflow-y-auto rounded-lg border bg-popover text-popover-foreground shadow-lg" aria-label="Notifications">
    {!items.length && <p className="px-3 py-5 text-center text-xs text-muted-foreground">Nothing needs you.</p>}
    <ul className="divide-y">{items.map(n => <li key={n.id} className="px-3 py-2">
     <button className="block w-full text-left" onClick={() => n.kind !== 'config' && go(n)} title={KIND[n.kind]}>
      <span className="flex items-center gap-1.5 text-[12.5px]"><span className={`size-1.5 shrink-0 rounded-full ${TONE[n.kind].dot}`} />
       <strong className="min-w-0 truncate font-semibold">{n.kind === 'config' ? KIND.config : 'agent' in n ? agentLabel(n.agent) : n.task.title || n.task.text.split('\n')[0]}</strong>
       <span className={`ml-auto shrink-0 text-[11px] ${TONE[n.kind].text}`}>{KIND[n.kind]}</span></span>
      <span className="mt-0.5 block truncate pl-3 text-[11.5px] text-muted-foreground" title={groupOf(n)}>{groupOf(n)} · {'agent' in n ? n.agent.dialog?.question || n.agent.wait || n.agent.prompt : n.kind === 'config' ? n.message : n.reason}</span>
     </button>
     {(n.kind === 'waiting' && !!n.agent.dialog?.options?.length || n.kind === 'error') && <div className="mt-1.5 flex flex-wrap gap-1 pl-3">
      {n.kind === 'waiting' && n.agent.dialog?.options?.map(o => <Button key={o.Key} size="xs" variant="outline" disabled={busy === n.id} onClick={() => void answer(n.id, {pane:n.agent.pane,data:o.Key,dialog:n.agent.dialog})}>{o.Label}</Button>)}
      {n.kind === 'error' && <Button size="xs" variant="ghost" className="text-destructive" onClick={() => { setOpen(false); setKill(n.agent) }}>Kill…</Button>}
     </div>}
     {(n.kind === 'blocked' || (n.kind === 'waiting' && !n.agent.dialog?.options?.length)) && <Reply n={n} dir={n.kind === 'blocked' ? n.dir : dir} done={() => setOpen(false)} />}
    </li>)}</ul>
   </Popover.Content></Popover.Portal>
  </Popover.Root>
  {kill && <KillDialog pane={kill.pane} name={agentLabel(kill)} onOpenChange={value => {if (!value) setKill(undefined)}} />}
 </>
}
