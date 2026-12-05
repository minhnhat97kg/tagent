import { afterEach, beforeEach, expect, test, vi } from "vitest"
import { act, cleanup, render } from "@testing-library/react"
import type { RefObject } from "react"
import { VoiceInput } from "./VoiceInput"

// jsdom has no recogniser: every test drives this fake through the handlers the component installs.
class Recogniser {
  static made: Recogniser[] = []
  lang = ""
  interimResults = false
  continuous = false
  onresult: ((e: SpeechRecognitionEvent) => void) | null = null
  onerror: ((e: SpeechRecognitionErrorEvent) => void) | null = null
  onend: (() => void) | null = null
  start = vi.fn()
  stop = vi.fn()
  abort = vi.fn()
  constructor() { Recogniser.made.push(this) }
}

const list = (...rs: { text: string; final: boolean }[]) => {
  const l = rs.map(r => Object.assign([{ transcript: r.text, confidence: 1 }], { isFinal: r.final }))
  return Object.assign(l, { item: (i: number) => l[i] }) as unknown as SpeechRecognitionResultList
}
const result = (r: Recogniser, text: string, final: boolean) =>
  r.onresult!({ results: list({ text, final }), resultIndex: 0 } as unknown as SpeechRecognitionEvent)
const error = (r: Recogniser, code: string) => r.onerror!({ error: code } as unknown as SpeechRecognitionErrorEvent)

const setup = () => {
  const win = { postMessage: vi.fn() }
  const view = render(<VoiceInput frame={{ current: { contentWindow: win } } as unknown as RefObject<HTMLIFrameElement | null>} />)
  const send = (data: unknown, source: unknown = win) =>
    act(() => { window.dispatchEvent(new MessageEvent("message", { data, source: source as Window })) })
  const sent = (tagent: string) => win.postMessage.mock.calls.map(c => c[0]).filter(m => m.tagent === tagent)
  return { ...view, send, sent, hold: (on: boolean) => send({ tagent: "mic", on }) }
}

beforeEach(() => {
  Recogniser.made = []
  vi.stubGlobal("SpeechRecognition", Recogniser)
  Object.defineProperty(window, "isSecureContext", { configurable: true, value: true })
  Object.defineProperty(document, "hidden", { configurable: true, value: false })
})

afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
  vi.useRealTimers()
})

test("records while held and posts the words for the input", () => {
  const p = setup()
  expect(Recogniser.made).toHaveLength(0)
  p.hold(true)
  const r = Recogniser.made[0]!
  expect([r.lang, r.interimResults, r.continuous]).toEqual(["vi-VN", true, true])
  act(() => result(r, "xin chào", false))
  act(() => result(r, "xin chào em", true))
  p.hold(false)
  expect(r.stop).toHaveBeenCalled()
  act(() => r.onend!())
  expect(p.sent("voice").map(m => m.text)).toEqual(["xin chào", "xin chào em"])
  expect(p.sent("voice-status").at(-1)).toMatchObject({ rec: false, error: "" })
})

test("answers hello, and ignores other windows", () => {
  const p = setup()
  const n = p.sent("voice-status").length
  p.send({ tagent: "mic-hello" })
  expect(p.sent("voice-status")).toHaveLength(n + 1)
  p.send({ tagent: "mic", on: true }, window)
  expect(Recogniser.made).toHaveLength(0)
})

test("gives up when the engine never fires end", () => {
  vi.useFakeTimers()
  const p = setup()
  p.hold(true); p.hold(false)
  act(() => vi.advanceTimersByTime(1500))
  expect(Recogniser.made[0]!.abort).toHaveBeenCalled()
  expect(p.sent("voice-status").at(-1)).toMatchObject({ rec: false })
})

test("reports errors", () => {
  const p = setup()
  p.hold(true)
  act(() => error(Recogniser.made[0]!, "not-allowed"))
  expect(p.sent("voice-status").at(-1).error).toContain("micro")
  vi.stubGlobal("SpeechRecognition", undefined)
  p.hold(true)
  expect(p.sent("voice-status").at(-1).error).toContain("không hỗ trợ")
  Object.defineProperty(window, "isSecureContext", { configurable: true, value: false })
  p.hold(true)
  expect(p.sent("voice-status").at(-1).error).toContain("HTTPS")
})

test("aborts when the avatar speaks, the tab hides, or on unmount", () => {
  const p = setup()
  p.hold(true)
  p.send({ tagent: "avatar-speaking", on: true })
  expect(Recogniser.made[0]!.abort).toHaveBeenCalled()
  p.hold(true)
  Object.defineProperty(document, "hidden", { configurable: true, value: true })
  act(() => { document.dispatchEvent(new Event("visibilitychange")) })
  expect(Recogniser.made[1]!.abort).toHaveBeenCalled()
  act(() => result(Recogniser.made[1]!, "muộn", true))
  expect(p.sent("voice")).toHaveLength(0)
  p.hold(true)
  p.unmount()
  expect(Recogniser.made[2]!.abort).toHaveBeenCalled()
})
