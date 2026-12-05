import { expect, test } from "vitest"
import { acItems, sections, toggle } from "./sections"

const text = [
  "Preamble line",
  "## Requirement",
  "Do the thing.",
  "## Acceptance criteria",
  "- [ ] first",
  "- second",
  "  continued",
  "## Out of scope",
  "- nothing else",
].join("\n")

test("sections split the known headings and keep every other line", () => {
  const s = sections(text)
  expect(s.rest).toBe("Preamble line")
  expect(s.requirement).toBe("Do the thing.")
  expect(s.ac).toBe("- [ ] first\n- second\n  continued")
  expect(s.outOfScope).toBe("- nothing else")
  const all = [s.rest, s.requirement, s.ac, s.outOfScope].join("\n")
  for (const line of text.split("\n")) {
    if (/^## (Requirement|Acceptance criteria|Out of scope)$/.test(line)) continue
    expect(all).toContain(line)
  }
})

test("a description without headings stays in full under Description", () => {
  const plain = "No headings here.\n\n- one\n- two"
  const s = sections(plain)
  expect(s.rest).toBe(plain)
  expect(s.requirement + s.ac + s.outOfScope).toBe("")
})

test("unknown headings and a fenced ## stay in the text", () => {
  const s = sections("# Title\n## Notes\nkeep me\n```\n## Requirement\n```\n## Requirement\nreal")
  expect(s.rest).toContain("## Notes")
  expect(s.rest).toContain("## Requirement")
  expect(s.requirement).toBe("real")
})

test("acItems numbers the original lines and keeps continuations", () => {
  const items = acItems(sections(text).ac, sections(text).acLine)
  expect(items.map(i => [i.line, i.text, i.box, i.checked])).toEqual([
    [4, "first", true, false],
    [5, "second\ncontinued", true, false],
  ])
})

test("toggling changes only the clicked line", () => {
  const lines = text.split("\n")
  const once = toggle(text, 4)
  expect(once.split("\n")[4]).toBe("- [x] first")
  expect(once.split("\n").filter((_, i) => i !== 4)).toEqual(lines.filter((_, i) => i !== 4))
  expect(toggle(once, 4).split("\n")[4]).toBe("- [ ] first")
  // A plain list item gains a checked box; its text is untouched.
  expect(toggle(text, 5).split("\n")[5]).toBe("- [x] second")
  // A line that is not a list keeps every character.
  expect(toggle(text, 3)).toBe(text)
})

test("two identical items only toggle the one clicked", () => {
  const t = "## Acceptance criteria\n- [ ] same\n- [ ] same"
  const out = toggle(t, 2)
  expect(out.split("\n")).toEqual(["## Acceptance criteria", "- [ ] same", "- [x] same"])
})
