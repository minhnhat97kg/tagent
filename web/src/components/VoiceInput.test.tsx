import { afterEach, beforeEach, expect, test, vi } from "vitest"
import { act, cleanup, fireEvent, render, screen } from "@testing-library/react"
import type { RefObject } from "react"
import { VoiceInput } from "./VoiceInput"
import { VOICE_KEY } from "@/lib/voice"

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

const frame = () => {
  const win = { postMessage: vi.fn() }
  return { win, ref: { current: { contentWindow: win } } as unknown as RefObject<HTMLIFrameElement | null> }
}
const mic = (name: string) => screen.getByRole("button", { name }) as HTMLButtonElement
const enable = () => fireEvent.click(mic("Bật micro"))
const toggle = () => fireEvent.click(mic("Nhấn để nói"))
const pane = (win: unknown, data: unknown) =>
  act(() => { window.dispatchEvent(new MessageEvent("message", { data, source: win as Window })) })

beforeEach(() => {
  localStorage.clear()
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

test("voice taps to start and taps again to send", () => {
  const f = frame()
  render(<VoiceInput frame={f.ref} />)
  enable()
  const b = mic("Nhấn để nói")
  // a real tap is pointerdown -> pointerup -> click; the click must not stop the session it just started
  const tap = () => {
    fireEvent.pointerDown(b, { pointerId: 1, pointerType: "touch", button: 0 })
    fireEvent.pointerUp(b, { pointerId: 1, pointerType: "touch" })
    fireEvent.click(b)
  }
  tap()
  const r = Recogniser.made[0]!
  expect(r.start).toHaveBeenCalledTimes(1)
  expect(r.stop).not.toHaveBeenCalled()
  act(() => result(r, "xin chào em", true))
  tap()
  expect(r.stop).toHaveBeenCalledTimes(1)
  act(() => r.onend!())
  expect(f.win.postMessage).toHaveBeenCalledWith({ tagent: "voice", text: "xin chào em" }, "*")
  expect(f.win.postMessage).toHaveBeenCalledTimes(1)
})

test("voice holds to talk", () => {
  vi.useFakeTimers()
  const f = frame()
  render(<VoiceInput frame={f.ref} />)
  enable()
  const b = mic("Nhấn để nói")
  fireEvent.pointerDown(b, { pointerId: 1, pointerType: "touch", button: 0 })
  const r = Recogniser.made[0]!
  expect(r.start).toHaveBeenCalled()
  act(() => result(r, "giữ để nói", true))
  act(() => { vi.advanceTimersByTime(500) })
  fireEvent.pointerUp(b, { pointerId: 1, pointerType: "touch" })
  expect(r.stop).toHaveBeenCalled() // released after the hold: stop and send
  act(() => r.onend!())
  expect(f.win.postMessage).toHaveBeenCalledWith({ tagent: "voice", text: "giữ để nói" }, "*")
  fireEvent.click(b) // the click that follows the release must not start a second recording
  expect(Recogniser.made).toHaveLength(1)
})

test("voice sends the final text once on stop", () => {
  const f = frame()
  render(<VoiceInput frame={f.ref} />)
  expect(Recogniser.made).toHaveLength(0) // off: no recogniser until the user opts in
  enable()
  expect(Recogniser.made).toHaveLength(0) // enabling alone never listens
  toggle()
  const r = Recogniser.made[0]!
  expect(r.start).toHaveBeenCalled()
  expect([r.lang, r.interimResults, r.continuous]).toEqual(["vi-VN", true, false])
  act(() => result(r, "xin chào", false))
  expect(screen.getByText("xin chào")).toBeTruthy()
  act(() => result(r, "xin chào em", true))
  fireEvent.click(mic("Dừng ghi"))
  expect(r.stop).toHaveBeenCalled()
  act(() => r.onend!())
  expect(f.win.postMessage).toHaveBeenCalledTimes(1)
  expect(f.win.postMessage).toHaveBeenCalledWith({ tagent: "voice", text: "xin chào em" }, "*")
  expect(mic("Nhấn để nói").disabled).toBe(false) // never stuck recording
})

test("voice sends when the engine never fires end", () => {
  vi.useFakeTimers()
  const f = frame()
  render(<VoiceInput frame={f.ref} />)
  enable(); toggle()
  const r = Recogniser.made[0]!
  act(() => result(r, "một câu", true))
  fireEvent.click(mic("Dừng ghi"))
  act(() => vi.advanceTimersByTime(1500))
  expect(f.win.postMessage).toHaveBeenCalledWith({ tagent: "voice", text: "một câu" }, "*")
  fireEvent.click(mic("Nhấn để nói"))
  act(() => { Recogniser.made[1]!.onend?.() }) // stop() then onend: no second send
  expect(f.win.postMessage).toHaveBeenCalledTimes(1)
})

test("voice ignores an empty transcript", () => {
  const f = frame()
  render(<VoiceInput frame={f.ref} />)
  enable(); toggle()
  const r = Recogniser.made[0]!
  act(() => result(r, "   ", true))
  fireEvent.click(mic("Dừng ghi"))
  act(() => r.onend!())
  expect(f.win.postMessage).not.toHaveBeenCalled()
  expect(mic("Nhấn để nói").disabled).toBe(false)
})

test("voice default off, and a stored flag never listens by itself", () => {
  localStorage.setItem(VOICE_KEY, "1")
  const f = frame()
  render(<VoiceInput frame={f.ref} />)
  expect(Recogniser.made).toHaveLength(0)
  expect(mic("Nhấn để nói").disabled).toBe(false) // enabled, idle
  expect(screen.getByTitle(/Google\/Apple/)).toBeTruthy() // says where the audio may go
})

test("voice stores the opt-in and can be turned off", () => {
  const f = frame()
  render(<VoiceInput frame={f.ref} />)
  enable()
  expect(localStorage.getItem(VOICE_KEY)).toBe("1")
  expect(mic("Nhấn để nói")).toBeTruthy()
  fireEvent.click(screen.getByRole("button", { name: "Tắt" }))
  expect(localStorage.getItem(VOICE_KEY)).toBeNull()
  expect(mic("Bật micro")).toBeTruthy()
})

test("voice maps errors", () => {
  const f = frame()
  render(<VoiceInput frame={f.ref} />)
  enable(); toggle()
  const r = Recogniser.made[0]!
  act(() => error(r, "not-allowed"))
  expect(screen.getByText(/Chưa được phép dùng micro/)).toBeTruthy()
  expect(f.win.postMessage).not.toHaveBeenCalled()
  expect(mic("Nhấn để nói").disabled).toBe(false) // usable again for a retry
})

test("voice says nothing after no-speech", () => {
  const f = frame()
  render(<VoiceInput frame={f.ref} />)
  enable(); toggle()
  const r = Recogniser.made[0]!
  act(() => error(r, "no-speech"))
  expect(f.win.postMessage).not.toHaveBeenCalled()
  expect(screen.queryByText(/Lỗi nhận giọng nói/)).toBeNull()
})

test("voice disabled on an insecure context", () => {
  Object.defineProperty(window, "isSecureContext", { configurable: true, value: false })
  render(<VoiceInput frame={frame().ref} />)
  const b = mic("Bật micro")
  expect(b.disabled).toBe(true)
  expect(screen.getByText(/HTTPS hoặc localhost/)).toBeTruthy()
})

test("voice disabled without an engine", () => {
  vi.stubGlobal("SpeechRecognition", undefined)
  render(<VoiceInput frame={frame().ref} />)
  expect(mic("Bật micro").disabled).toBe(true)
  expect(screen.getByText(/không hỗ trợ nhận giọng nói/)).toBeTruthy()
})

test("voice resets after start throws", () => {
  class Broken extends Recogniser { start = vi.fn(() => { throw new Error("already started") }) }
  vi.stubGlobal("SpeechRecognition", Broken)
  const f = frame()
  render(<VoiceInput frame={f.ref} />)
  enable(); toggle()
  expect(Broken.made[0]!.start).toHaveBeenCalled()
  expect(mic("Nhấn để nói").disabled).toBe(false)
  expect(screen.getByText(/Không bắt đầu được micro/)).toBeTruthy()
})

test("voice pauses while the avatar speaks", () => {
  const f = frame()
  render(<VoiceInput frame={f.ref} />)
  enable()
  pane(f.win, { tagent: "avatar-speaking", on: true })
  expect(mic("Nhấn để nói").disabled).toBe(true)
  expect(screen.getByText(/Đợi trợ lý nói xong/)).toBeTruthy()
  pane(f.win, { tagent: "avatar-speaking", on: false })
  expect(mic("Nhấn để nói").disabled).toBe(false)
})

test("voice aborts a recording when the avatar starts speaking", () => {
  const f = frame()
  render(<VoiceInput frame={f.ref} />)
  enable(); toggle()
  const r = Recogniser.made[0]!
  pane(f.win, { tagent: "avatar-speaking", on: true })
  expect(r.abort).toHaveBeenCalled()
  act(() => r.onend!())
  expect(f.win.postMessage).not.toHaveBeenCalled()
})

test("voice ignores avatar-speaking from another source", () => {
  const f = frame()
  render(<VoiceInput frame={f.ref} />)
  enable()
  pane(window, { tagent: "avatar-speaking", on: true })
  expect(mic("Nhấn để nói").disabled).toBe(false)
  pane(f.win, { tagent: "other", on: true })
  expect(mic("Nhấn để nói").disabled).toBe(false)
})

test("voice speaking pause times out", () => {
  vi.useFakeTimers()
  const f = frame()
  render(<VoiceInput frame={f.ref} />)
  enable()
  pane(f.win, { tagent: "avatar-speaking", on: true })
  expect(mic("Nhấn để nói").disabled).toBe(true)
  act(() => vi.advanceTimersByTime(60000))
  expect(mic("Nhấn để nói").disabled).toBe(false) // a lost on:false cannot kill the mic
})

test("voice aborts when the tab is hidden", () => {
  const f = frame()
  render(<VoiceInput frame={f.ref} />)
  enable(); toggle()
  const r = Recogniser.made[0]!
  Object.defineProperty(document, "hidden", { configurable: true, value: true })
  act(() => { document.dispatchEvent(new Event("visibilitychange")) })
  expect(r.abort).toHaveBeenCalled()
  act(() => r.onend!())
  expect(f.win.postMessage).not.toHaveBeenCalled()
})

test("voice cleans up on unmount", () => {
  const f = frame()
  const { unmount } = render(<VoiceInput frame={f.ref} />)
  enable(); toggle()
  const r = Recogniser.made[0]!
  unmount()
  expect(r.abort).toHaveBeenCalled()
  pane(f.win, { tagent: "avatar-speaking", on: true }) // listener is gone: no state update on an unmounted tree
})
