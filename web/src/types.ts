// Shapes from internal/web/server.go. Go structs without json tags (Job, Option,
// Task fields are tagged) keep their Go field names; nil slices arrive as null.
export interface Option { Key: string; Label: string }
export interface Dialog { question: string; options: Option[] | null }

export interface Agent {
  pinned?: boolean
  pane: string
  name: string
  agent: string
  status: string
  session: string
  window: string
  path: string
  project: string
  prompt: string
  stuck?: string
  wait?: string
  started?: number
  branch?: string
  hidden?: boolean
  dialog?: Dialog | null
  subagents?: string[] | null
}

// Role is an agent definition from /api/roles: harness, model and effort from board.yaml, instructions from its file.
export interface Role {
  name: string
  harness: string // legacy: a role without a tier runs on it; "" for a tier role
  model: string // legacy, as harness
  effort: string // legacy, as harness
  deprecated?: string[] // legacy fields a role without a tier still carries: harness, model, effort
  source: "repo" | "legacy" | "global" | "board"
  path: string
  instructions: string
  running: number
  panes: { pane: string; name: string; status: string }[] | null
  usedBy: string[] | null
  tier?: string // harness, model and effort come from routing.yaml's candidates
  // Context: undefined keeps the harness default; [] means none (skills, mcp only).
  skills?: string[]
  mcp?: string[]
  tools?: string[]
  allow?: string[]
  deny?: string[]
}

export interface State {
  agents: Agent[]
  harnesses: string[] | null
  efforts?: Record<string, string[]> // each harness's effort levels, from harnesses.yml
  models: Record<string, string[]> | null
  host: string
  projects: string[] | null
  compact?: boolean
}

export interface Task {
 title: string
 workflow?: string
 priority?: "high" | "normal" | "low"
 needs?: string[] | null
 auto_start?: boolean
 comments: { id?: string; author: string; body: string; created?: string }[] | null
  id: string
  text: string
  status: string
  assignees: string[] | null
  created: string
  updated: string
  note?: string
}

export interface Project {
  defaultWorkflow?: string
  problems?: string[]
  statuses: { id: string; role: string; run: string }[]
  workers?: Record<string, { role: string; pane: string; live: boolean }>
  // Roles whose pane is working on each ticket right now (ticket id -> roles).
  running?: Record<string, string[]>
  blockedReasons?: Record<string, string>
  workflows?: Workflow[]
  dir: string
  tasks: Task[] | null
  roles: string[] | null
}


// RoutingView is /api/routing: the account's routing.yaml with quota and selection computed by the server.
export interface RoutingWindow { usedPercent: number | null; resetsAt: string | null }
export interface RoutingCandidate {
  ref: string; state: string; why: string
  effort: string // from #effort; "" = none
  until: number | null; threshold: number | null; used: number | null
  selected: boolean; spilled: boolean
}
export interface RoutingTier { name: string; usedBy: string[]; candidates: RoutingCandidate[]; selected: string; reason: string }
export interface RoutingView {
  path: string
  error?: string
  limits: Record<string, number>
  when_exhausted: string
  harnesses: string[] // the harnesses.yml names a candidate may name
  efforts: Record<string, string[]> // each harness's effort levels; a candidate picks from its own
  providers: { id: string; name: string; five: RoutingWindow; week: RoutingWindow; stale: boolean }[]
  tiers: RoutingTier[]
  roles: { name: string; tier?: string; maxInstances: number }[] // board roles; maxInstances 0 = no limit
}
export interface Overview { dir: string; project: string; attention: { needed: boolean; text: string; items?: {kind: string; text: string; pane: string | null; count: number}[] }; providers: {name: string; usedPercent: number | null; weeklyPercent: number | null; stale: boolean}[]; harnesses?: {harness: string; label: string; usedPercent: number | null; error: boolean}[]; tokens: {today: number; total7d: number; sparkline: string; days: {date: string; tokens: number}[]} }
// TicketWorkplace is where a ticket's workflow keeps its work; error replaces the rest when the recipe cannot be resolved.
export interface TicketWorkplace { type?: string; cleanup?: string; location?: string; state?: string; error?: string }
export interface Workflow { name: string; description: string; global: boolean; file: string; error: string; jobs: { id: string; status: string; agent: string; run: string }[] }

// RunEntry is one entry into a step of a ticket's workflow run. The dispatch
// details and end are absent on old entries and on the current one.
export interface UsageCount { Input: number; Output: number; CacheRead: number; CacheWrite: number; Total: number }
// Money is an API-equivalent USD estimate; low < high only when the input/output split is unknown.
export interface Money { low: number; high: number }
export interface JobUsage { role: string; harness: string; model: string; effort: string; loops: number; elapsed: number; count: UsageCount; has: boolean; live: boolean; cost?: Money }
export interface TicketUsage { jobs: JobUsage[]; models: { harness: string; model: string; count: UsageCount; has: boolean }[]; total: UsageCount; partial: boolean; elapsed: number; loops: number; cost?: Money; unpriced?: boolean }

export interface RunEntry {
  seq: number
  step: string
  loop: number
  role?: string
  harness?: string
  model?: string
  effort?: string
  tier?: string
  route?: string
  pane?: string
  pane_name?: string
  prompt?: string
  start: string
  end?: string
  duration: number
  result: string
  comment?: string
  comment_id?: string
  reason?: string
  outputs?: Record<string, string> | null
  exit_code?: number
  attachments?: { name: string; file: string }[] | null
}

export interface RunView {
  ticket: string
  title: string
  workflow: string
  inputs?: Record<string, string> | null
  status: string
  started: string
  total: number
  entries: RunEntry[] | null
  flow: { job: string; status: string; count: number; current: boolean }[]
}
