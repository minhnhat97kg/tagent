import { expect, test } from "vitest"
import html from "../../../examples/panes/assistant.html?raw"

// The pane keeps its text helpers between these markers, away from the DOM, so they can be tested here.
const block = html.slice(html.indexOf("// pure:start"), html.indexOf("// pure:end"))
const pane = new Function(`${block}\nreturn { images, face, clean, voiceText }`)() as {
  images: (text: string) => { src: string; alt: string; remote: boolean }[]
  face: (text: string) => string | null
  clean: (text: string) => string
  voiceText: (data: unknown) => string
}

test("extracts images", () => {
  const text = "Xem ![mèo](https://cdn.example.com/cat.png) và https://x.test/dog.JPG?x=1 nhé. Ảnh local ~/.config/tagent/media/a.png và /tmp/b.webp."
  expect(pane.images(text)).toEqual([
    { src: "https://cdn.example.com/cat.png", alt: "mèo", remote: true },
    { src: "https://x.test/dog.JPG?x=1", alt: "", remote: true },
    { src: "~/.config/tagent/media/a.png", alt: "", remote: false },
  ])
  expect(pane.images("![a](https://x.test/a.png) https://x.test/a.png")).toEqual([{ src: "https://x.test/a.png", alt: "a", remote: true }])
  expect(pane.images("https://x.test/a.png. /tmp/a.png, xem tiếp")).toEqual([
    { src: "https://x.test/a.png", alt: "", remote: true },
    { src: "/tmp/a.png", alt: "", remote: false },
  ])
  expect(pane.images("https://x.test/a.png /tmp/a.png /tmp/b.png /tmp/c.png")).toHaveLength(3)
  expect(pane.images("không có ảnh")).toEqual([])
})

test("never speaks urls", () => {
  expect(pane.clean("Xem ![mèo](https://x.test/cat.png) https://x.test/y và /tmp/z.png nhé 😂 <laugh>")).toBe("Xem và nhé <laugh>")
  expect(pane.clean("![alt](https://x.test/cat.png)")).toBe("")
  expect(pane.clean("![a](https://x.test/cat.png).")).toBe("")
  expect(pane.clean("<laugh> ![a](https://x.test/cat.png)!")).toBe("<laugh>")
  expect(pane.clean("https://x.test/a.png.")).toBe("")
  expect(pane.clean("https://x.test/a.png /tmp/b.webp")).toBe("")
})

test("picks face by precedence", () => {
  expect(pane.face("<laugh> 😭")).toBe("laugh")
  expect(pane.face("wow 😱")).toBe("shock")
  expect(pane.face("Ngại quá")).toBe("blush")
  expect(pane.face("😴")).toBe("sleepy")
  expect(pane.face("Sao??")).toBe("huh")
  expect(pane.face("Bạn khỏe không?")).toBeNull()
  expect(pane.face("Ổn thôi.")).toBeNull()
})

test("takes a voice line from the parent, and only a text one", () => {
  expect(pane.voiceText({ tagent: "voice", text: "  xin chào em  " })).toBe("xin chào em")
  expect(pane.voiceText({ tagent: "voice", text: "   " })).toBe("")
  expect(pane.voiceText({ tagent: "voice", text: 42 })).toBe("")
  expect(pane.voiceText({ tagent: "voice" })).toBe("")
  expect(pane.voiceText({ tagent: "gaze", x: 1, y: 1 })).toBe("")
  expect(pane.voiceText(null)).toBe("")
  expect(pane.voiceText({ tagent: "voice", text: "a".repeat(2500) })).toHaveLength(2000)
})
