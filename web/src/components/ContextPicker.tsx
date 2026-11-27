export type LibraryItem = { name: string; source?: string; approved?: boolean }

// ContextPicker lists library items as checkboxes for one role field. Undefined is
// the harness default, a list names exactly those items, and [] is none.
// locked says why no item can be picked; note is the harness limit under the list.
export function ContextPicker({ label, items, value, disabled, locked, note, onChange }: {
  label: string
  items: LibraryItem[]
  value: string[] | undefined
  disabled: boolean
  locked?: string
  note?: string
  onChange: (value: string[] | undefined) => void
}) {
  const chosen = value ?? []
  const byName = new Map(items.map(i => [i.name, i]))
  // A name the role holds but the library no longer has stays visible, so it can be unchecked.
  const names = [...items.map(i => i.name), ...chosen.filter(n => !byName.has(n))]
  const applied = value === undefined ? "harness default" : chosen.length ? chosen.join(", ") : "none"
  const pickable = value !== undefined && !locked
  const toggle = (name: string, on: boolean) => onChange(on ? [...chosen, name] : chosen.filter(n => n !== name))
  return <fieldset aria-label={label} disabled={disabled} className="min-w-0 rounded-lg border p-2.5 text-[12px] disabled:opacity-60">
    <legend className="px-1 font-medium">{label}</legend>
    <label className="flex items-center gap-2 pb-1.5">
      <input type="checkbox" aria-label={`${label} harness default`} checked={value === undefined} onChange={e => onChange(e.target.checked ? undefined : [])} />
      Harness default
    </label>
    {names.length === 0 ? <p className="text-muted-foreground">The library has none yet. Import them in <a className="underline" href={label === "Skills" ? "#/settings/skills" : "#/settings/mcp"}>Settings</a>.</p>
      : names.map(name => {
        const item = byName.get(name)
        return <label key={name} className="flex items-center gap-2 py-0.5">
          <input type="checkbox" aria-label={name} disabled={!pickable} checked={chosen.includes(name)} onChange={e => toggle(name, e.target.checked)} />
          <span className="min-w-0 truncate">{name}</span>
          {!item && <span className="text-amber-600">not in library</span>}
          {item?.approved === false && <span className="text-amber-600">needs approval</span>}
        </label>
      })}
    <p className="pt-1 text-muted-foreground">Applied: <span className="text-foreground">{applied}</span></p>
    {locked && <p className="text-amber-700">{locked}</p>}
    {note && <p className="text-muted-foreground">{note}</p>}
  </fieldset>
}
