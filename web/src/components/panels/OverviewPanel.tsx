import { Fragment, useState } from "react"
import { Gauge, ListChecks } from "lucide-react"
import { Button } from "@/components/ui/button"
import { DropdownMenu, DropdownMenuCheckboxItem, DropdownMenuContent, DropdownMenuLabel, DropdownMenuTrigger } from "@/components/ui/dropdown-menu"
import { PaneHeader } from "@/components/PaneChrome"
import { useMedia } from "@/hooks/useMedia"
import { useSize } from "@/hooks/useSize"
import { loadHidden, saveHidden } from "@/lib/usageSelection"
import type { Overview } from "@/types"

const compact = (n: number) => Intl.NumberFormat("en", { notation: "compact", maximumFractionDigits: 1 }).format(n)
const pct = (n: number | null) => (n === null ? "–" : `${Math.round(n)}%`)
// A quota bar is neutral: a full bar is normal use, not an alert. Red is reserved for a real block (none is reported here).
const level = (n: number | null) => (n === null ? "bg-muted-foreground/30" : "bg-foreground/60")

// marker draws a tick at a percent (a spill threshold) over the bar.
export function Meter({ label, value, labelClass = "w-5", marker }: { label: string; value: number | null; labelClass?: string; marker?: number | null }) {
  const v = value === null ? 0 : Math.max(0, Math.min(100, value))
  return <div className="flex min-w-0 flex-1 items-center gap-1.5" title={`${label}: ${value === null ? "unknown" : `${Math.round(value)}% used`}`}>
    {label && <span className={`${labelClass} shrink-0 text-[10.5px] text-muted-foreground`}>{label}</span>}
    <div className="relative h-1.5 min-w-0 flex-1 overflow-hidden rounded-full bg-muted"><div className={`h-full rounded-full ${level(value)}`} style={{ width: `${v}%` }} />
      {marker != null && <span className="absolute inset-y-0 w-px bg-foreground" style={{ left: `${marker}%` }} />}</div>
    <span className="w-8 shrink-0 text-right text-[11.5px] font-medium tabular-nums">{value === null ? "–" : `${Math.round(value)}%`}</span>
  </div>
}

// Tokens per day as plain bars: one series, muted, today emphasised; the exact numbers live in the tooltip.
function Bars({ days }: { days: { date: string; tokens: number }[] }) {
  const max = Math.max(1, ...days.map(d => d.tokens))
  return <div className="flex h-8 items-end gap-[2px]" role="img" aria-label={`Tokens per day, last ${days.length} days`}>
    {days.map((d, i) => <div key={d.date} title={`${d.date}: ${compact(d.tokens)}`} className={`min-w-0 flex-1 rounded-t-[2px] ${i === days.length - 1 ? "bg-brand" : "bg-brand/25"}`}
      style={{ height: `${Math.max(d.tokens ? 8 : 2, (d.tokens / max) * 100)}%` }} />)}
  </div>
}

const ARC = ["stroke-foreground/70", "stroke-brand", "stroke-foreground/35"]
const DOT = ["bg-foreground/70", "bg-brand", "bg-foreground/35"]

// Rings is a small donut: one arc per window, the first outermost. The numbers sit beside it as text.
function Rings({ values }: { values: { label: string; value: number | null }[] }) {
  return <svg viewBox="0 0 32 32" className="size-8 shrink-0 -rotate-90" role="img" aria-label={values.map(v => `${v.label}: ${pct(v.value)}`.trim()).join(", ")}>
    {values.map(({ value }, i) => {
      const r = values.length > 2 ? 14.5 - i * 4 : 14 - i * 5.5
      if (r <= 0) return null // ponytail: a 5th window gets no ring, its number still shows
      return <g key={i} fill="none" strokeWidth={values.length > 2 ? 3 : 4}>
          <circle cx={16} cy={16} r={r} className="stroke-accent" />
        {!!value && <circle cx={16} cy={16} r={r} pathLength={100} strokeDasharray={`${Math.min(100, value)} 100`} className={ARC[i % 3]} />}
      </g>
    })}
  </svg>
}

function Donut({ name, note, empty = "–", values }: { name: string; note?: string; empty?: string; values: { label: string; value: number | null }[] }) {
  return <div className={`flex min-w-0 items-center gap-2 ${values.length > 2 ? "col-span-full" : ""}`}>
    <Rings values={values} />
    <div className="min-w-0 leading-tight">
      <div className="truncate text-[12px] font-medium">{name}{note && <span className="text-[10.5px] font-normal text-muted-foreground"> · {note}</span>}</div>
      <div className="flex flex-wrap gap-x-1 whitespace-nowrap text-[10.5px] tabular-nums text-muted-foreground">{values.map((v, i) => <span key={i} title={`${v.label}: ${v.value === null ? "unknown" : `${pct(v.value)} used`}`}>
        {values.length > 1 && <i className={`mr-0.5 inline-block size-1.5 rounded-full ${DOT[i % 3]}`} />}{v.label && `${v.label} `}{v.value === null ? <span>{empty}</span> : pct(v.value)}</span>)}</div>
    </div>
  </div>
}

type HarnessRow = NonNullable<Overview["harnesses"]>[number]

// usageGroups puts the configured rows under their harness, each with the id its selection is saved by and a name.
function usageGroups(rows: HarnessRow[]) {
  return [...new Set(rows.map(r => r.harness))].map(harness => {
    const own = rows.filter(r => r.harness === harness)
    return { harness, rows: own.map((r, i) => ({ ...r, id: JSON.stringify([harness, r.label || i]), name: r.label || (own.length > 1 ? `Usage ${i + 1}` : "Usage") })) }
  })
}

// OverviewPanel is the usage card: provider limits (5h and weekly windows), the configured harness usage and token spend.
// Under 200px of height (desktop only) the token spend goes; the quota meters stay.
export function OverviewPanel({ overview, className, days = 7, onDays }: { overview?: Overview; className?: string; days?: number; onDays?: (days: number) => void }) {
  const total = overview?.tokens.days.reduce((s, d) => s + d.tokens, 0) ?? 0
  const [ref, { h }] = useSize<HTMLElement>()
  const desktop = useMedia("(min-width: 768px)")
  const short = desktop && h > 0 && h < 200
  const [hidden, setHidden] = useState(loadHidden)
  const shows = (id: string) => !hidden.includes(id)
  const toggle = (id: string) => {
    const next = shows(id) ? [...hidden, id] : hidden.filter(x => x !== id)
    setHidden(next)
    saveHidden(next)
  }
  const providers = overview?.providers.map(p => ({ ...p, id: `provider:${p.name}` })) ?? []
  const groups = usageGroups(overview?.harnesses ?? [])
  const item = (id: string, name: string) => <DropdownMenuCheckboxItem key={id} className="pointer-coarse:py-2.5" checked={shows(id)}
    onCheckedChange={() => toggle(id)} onSelect={e => e.preventDefault()}>{name}</DropdownMenuCheckboxItem>
  return <section ref={ref} className={`rounded-lg border bg-card ${className ?? ""}`} aria-label="Usage">
    <PaneHeader className="min-h-8 border-b px-2.5">
      {/* One row at any width: the title truncates; the range control sits in the body so it never wraps the header. */}
      <div className="flex min-w-0 flex-1 items-center gap-1.5">
      <span className="flex size-5 shrink-0 items-center justify-center rounded-md bg-muted"><Gauge className="size-3.5 text-brand" /></span>
      <h2 className="mr-auto min-w-0 truncate text-[12.5px] font-semibold">Usage</h2>
      <a href="#/routing" className="shrink-0 whitespace-nowrap text-[11px] text-muted-foreground underline">Routing →</a>
      <DropdownMenu>
        <DropdownMenuTrigger asChild><Button variant="ghost" size="icon-xs" className="shrink-0 pointer-coarse:size-8" aria-label="Choose usage to show" title="Choose usage to show"><ListChecks /></Button></DropdownMenuTrigger>
        <DropdownMenuContent align="end">
          {providers.map(p => <Fragment key={p.id}><DropdownMenuLabel>{p.name}</DropdownMenuLabel>{item(p.id, "5h and 7d limits")}</Fragment>)}
          {groups.map(g => <Fragment key={g.harness}><DropdownMenuLabel>{g.harness} · harness</DropdownMenuLabel>{g.rows.map(r => item(r.id, r.name))}</Fragment>)}
        </DropdownMenuContent>
      </DropdownMenu>
      </div>
    </PaneHeader>
    {!overview ? <p className="p-2.5 text-xs text-muted-foreground">Loading usage…</p> : <div className="flex flex-col gap-2 p-2">
      <div className="grid grid-cols-[repeat(auto-fill,minmax(8.5rem,1fr))] gap-2 empty:hidden">
        {providers.filter(p => shows(p.id)).map(p => <Donut key={p.id} name={p.name} note={p.stale ? "stale" : undefined}
          values={[{ label: "5h", value: p.usedPercent }, { label: "7d", value: p.weeklyPercent }]} />)}
        {groups.map(g => {
          const rows = g.rows.filter(r => shows(r.id))
          return rows.length > 0 && <div key={g.harness} role="group" aria-label={`${g.harness} usage`} className={rows.length > 2 ? "col-span-full min-w-0" : "min-w-0"}
            title={rows.some(r => r.error) ? "A usage command failed or did not print a percentage" : undefined}>
            <Donut name={g.harness} empty={rows.some(r => r.error) ? "error" : undefined} values={rows.map(r => ({ label: r.label, value: r.error ? null : r.usedPercent }))} />
          </div>
        })}
      </div>
      <div className="flex items-end gap-2 border-t pt-2">
        {!short && <>
          <div className="shrink-0" title={`${compact(total)} in ${days}d`}>
            <div className="text-[10.5px] text-muted-foreground">Tokens today</div>
            <div className="text-[13px] font-semibold leading-tight tabular-nums">{compact(overview.tokens.today)}</div>
          </div>
          <div className="min-w-0 flex-1"><Bars days={overview.tokens.days} /></div>
        </>}
        <div className="ml-auto flex shrink-0 rounded-md bg-muted p-0.5 text-[10.5px]" role="group" aria-label="Range">
          {[1, 7, 30].map(d => <button key={d} aria-pressed={days === d} onClick={() => onDays?.(d)}
            className={`rounded px-1.5 py-px tabular-nums ${days === d ? "bg-card font-semibold shadow-sm" : "text-muted-foreground"}`}>{d}d</button>)}
        </div>
      </div>
    </div>}
  </section>
}
