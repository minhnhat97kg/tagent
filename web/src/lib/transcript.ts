// Chat view data: the harness transcript as the server sends it, tool calls merged with their results.

export interface Tool { name?: string; label?: string; callId?: string; input?: string; output?: string }
export interface Item { id: string; role: "user" | "assistant" | "tool" | "thinking"; text?: string; tool?: Tool; time?: string; model?: string }
export interface Feed {
  harness: string
  status: string
  items: Item[]
  cursor: string
  reset: boolean
  more: boolean
  unsupported?: boolean
  unreadable?: boolean
  queued: string[]
  screen?: string
  ask?: Ask
  context?: { used: number; window: number; percent: number }
}

// formatTokens shortens a token count: 950, 45.4k, 1.2M.
export function formatTokens(n: number): string {
  if (n >= 1_000_000) return `${(n / 1_000_000).toFixed(1).replace(/\.0$/, "")}M`
  if (n >= 1000) return `${(Math.round(n / 100) / 10).toString().replace(/\.0$/, "")}k`
  return String(n)
}

// A pending AskUserQuestion read off the agent's screen (the transcript has it only once answered).
export interface Ask { header?: string; question: string; summary?: string; options: { n: number; label: string; description?: string; checked?: boolean }[]; multi?: boolean; other?: boolean; otherN?: number }

export type Row = { kind: "msg"; item: Item } | { kind: "tool"; call: Item; output?: string }

// A tool call has a label; its result carries only the output (matched by callId).
export function toRows(items: Item[]): Row[] {
  const rows: Row[] = []
  const calls = new Map<string, Extract<Row, { kind: "tool" }>>()
  for (const it of items) {
    if (it.role !== "tool" || !it.tool) { rows.push({ kind: "msg", item: it }); continue }
    if (it.tool.label) {
      const row = { kind: "tool" as const, call: it }
      rows.push(row)
      if (it.tool.callId) calls.set(it.tool.callId, row)
    } else {
      const call = it.tool.callId ? calls.get(it.tool.callId) : undefined
      if (call) call.output = it.tool.output ?? ""
    }
  }
  return rows
}

// The tool the agent is running now: the last call still waiting for its result.
export function runningTool(rows: Row[]): string | undefined {
  const last = rows[rows.length - 1]
  if (last?.kind === "tool" && last.output === undefined) return last.call.tool?.label
  return undefined
}

const key = (pane: string) => `tagent.display.${pane}`
export type DisplayMode = "terminal" | "chat"

// Remembered per agent and device; storage can be blocked, so every access is guarded.
// Device-wide default from Settings: "auto" picks Chat on phones, Terminal elsewhere.
export type DisplayDefault = "auto" | DisplayMode
const DEFAULT_KEY = "tagent.agentDisplay"
export function getDisplayDefault(): DisplayDefault {
  let v: string | null = null
  try { v = localStorage.getItem(DEFAULT_KEY) } catch { /* blocked storage */ }
  return v === "terminal" || v === "chat" ? v : "auto"
}
export function setDisplayDefault(v: DisplayDefault) {
  try { localStorage.setItem(DEFAULT_KEY, v) } catch { /* not remembered */ }
}

export function getMode(pane: string, chatSupported: boolean): DisplayMode {
  if (!chatSupported) return "terminal"
  let saved: string | null = null
  try { saved = localStorage.getItem(key(pane)) } catch { /* private window or blocked storage */ }
  if (saved === "terminal" || saved === "chat") return saved
  const fallback = getDisplayDefault()
  if (fallback !== "auto") return fallback
  return typeof matchMedia === "function" && matchMedia("(max-width: 767px)").matches ? "chat" : "terminal"
}

export function setMode(pane: string, mode: DisplayMode) {
  try { localStorage.setItem(key(pane), mode) } catch { /* not remembered */ }
}

// clock: "14:05" for a message written today, "Nov 24 14:05" for an older one; "" when the time is missing or invalid.
export function clock(iso?: string, now = new Date()): string {
  const d = iso ? new Date(iso) : undefined
  if (!d || isNaN(d.getTime())) return ""
  const hm = d.toLocaleTimeString([], { hour: "2-digit", minute: "2-digit", hourCycle: "h23" })
  return d.toDateString() === now.toDateString() ? hm : `${d.toLocaleDateString([], { month: "short", day: "numeric" })} ${hm}`
}

// The model that wrote the newest assistant item.
export function currentModel(items: Item[]): string | undefined {
  for (let i = items.length - 1; i >= 0; i--) if (items[i]!.model) return items[i]!.model
  return undefined
}

// Harness-injected blocks that arrive as "user" messages: background-task notices and system reminders.
// The notices become one muted line each; reminders are dropped; what remains is the person's own text.
export function splitSystem(text: string): { text: string; notes: string[] } {
  const unescape = (t: string) => t.replace(/&lt;/g, "<").replace(/&gt;/g, ">").replace(/&quot;/g, '"').replace(/&amp;/g, "&")
  const notes: string[] = []
  const rest = text
    .replace(/<task-notification>([\s\S]*?)<\/task-notification>/g, (_, body: string) => {
      const summary = /<summary>([\s\S]*?)<\/summary>/.exec(body)?.[1]?.trim()
      notes.push(unescape(summary ?? "Background task finished").replace(/\s+/g, " "))
      return ""
    })
    .replace(/<command-name>([\s\S]*?)<\/command-name>/g, (_, n: string) => { notes.push(n.trim()); return "" })
    .replace(/<command-(?:message|args)>[\s\S]*?<\/command-(?:message|args)>/g, "")
    .replace(/<local-command-(?:stdout|stderr)>([\s\S]*?)<\/local-command-(?:stdout|stderr)>/g, (_, o: string) => {
      const t = o.replace(/\x1b?\[\d+(?:;\d+)*m/g, "").trim() // ANSI colour codes, with or without the ESC byte
      if (t) notes.push(t)
      return ""
    })
    .replace(/<system-reminder[^>]*>[\s\S]*?<\/system-reminder[^>]*>/g, "")
    .trim()
  return { text: rest, notes }
}

// createdTask: the ticket a tool call created (MCP task_add or `tagent task add`); both print the new id.
export function createdTask(row: Row): { id: string; title?: string } | undefined {
  if (row.kind !== "tool" || !row.output) return undefined
  const t = row.call.tool ?? {}
  if (/task_add$/.test(t.name ?? "")) {
    const id = /^\s*(\d+)\s*$/.exec(row.output)?.[1]
    if (!id) return undefined
    try { return { id, title: (JSON.parse(t.input ?? "") as { title?: string }).title } } catch { return { id } }
  }
  // Bash: `tagent task add` may be chained with other commands, so only its first output line must be the id.
  const id = /^\s*(\d+)\s*(?:\n|$)/.exec(row.output)?.[1]
  if (id && /^bash$/i.test(t.name ?? "") && /\btagent\s+task\s+add\b/.test(t.input ?? "")) return { id }
  return undefined
}
