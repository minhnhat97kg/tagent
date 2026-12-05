// Ticket descriptions carry the board's sections as `## ` headings. sections()
// splits the text without losing a line: only the three known heading lines are
// dropped, unknown headings and any preamble stay in rest.
export type Sections = { rest: string; requirement: string; ac: string; outOfScope: string; acLine: number }

type Key = keyof Omit<Sections, "acLine">

const KNOWN: Record<string, Key> = { requirement: "requirement", "acceptance criteria": "ac", "out of scope": "outOfScope" }

export function sections(text: string): Sections {
  const buf: Record<Key, string[]> = { rest: [], requirement: [], ac: [], outOfScope: [] }
  const lines = text.split("\n")
  let cur: Key = "rest"
  let fence = false
  let acAt = -1 // line index of the Acceptance criteria heading, -1 when missing
  lines.forEach((line, i) => {
    if (/^\s*```/.test(line)) fence = !fence
    const m = !fence && /^##\s+(.+?)\s*$/.exec(line)
    const key = m ? KNOWN[m[1]!.toLowerCase()] : undefined
    if (key) {
      cur = key
      if (key === "ac" && acAt < 0) acAt = i
      return
    }
    buf[cur].push(line)
  })
  const join = (k: Key) => buf[k].join("\n").trim()
  let acLine = acAt + 1
  while (acLine > 0 && acLine < lines.length && !lines[acLine]!.trim()) acLine++ // skip the blank lines trim() drops
  return { rest: join("rest"), requirement: join("requirement"), ac: join("ac"), outOfScope: join("outOfScope"), acLine: acAt < 0 || acLine >= lines.length ? 0 : acLine }
}

// ACItem is one row of the acceptance criteria; box marks a line that carries a
// checkbox (a plain list item gains one when it is ticked).
export type ACItem = { line: number; text: string; box: boolean; checked: boolean }

// acItems reads the criteria from a section body. start is the line index of the
// body in the original description, so toggle() can edit exactly that line.
export function acItems(ac: string, start: number): ACItem[] {
  const items: ACItem[] = []
  ac.split("\n").forEach((raw, i) => {
    if (!raw.trim()) return
    const boxed = /^\s*[-*] \[([ xX])\]\s*(.*)$/.exec(raw)
    if (boxed) {
      items.push({ line: start + i, text: boxed[2]!, box: true, checked: boxed[1]!.toLowerCase() === "x" })
      return
    }
    const plain = /^\s*[-*] (.*)$/.exec(raw)
    if (plain) {
      items.push({ line: start + i, text: plain[1]!, box: true, checked: false })
      return
    }
    if (/^\s+\S/.test(raw) && items.length) {
      items[items.length - 1]!.text += "\n" + raw.trim()
      return
    }
    items.push({ line: start + i, text: raw.trim(), box: false, checked: false })
  })
  return items
}

// toggle ticks or unticks the list line at index, changing nothing else. A plain
// list item becomes a ticked one.
export function toggle(text: string, line: number): string {
  const lines = text.split("\n")
  const cur = lines[line]
  if (cur === undefined) return text
  lines[line] =
    /^\s*[-*] \[ \]/.test(cur) ? cur.replace("[ ]", "[x]")
      : /^\s*[-*] \[[xX]\]/.test(cur) ? cur.replace(/\[[xX]\]/, "[ ]")
        : cur.replace(/^(\s*[-*]) /, "$1 [x] ")
  return lines.join("\n")
}
