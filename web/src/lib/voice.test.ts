import { afterEach, expect, test, vi } from "vitest"
import { VOICE_KEY, lastTranscript, loadVoice, pickTranscript, saveVoice, speakingOn, speechCtor, voiceError } from "./voice"

// Minimal SpeechRecognitionResultList: length and index access, which is all the helpers read.
const list = (...rs: { text: string; final: boolean }[]) => {
  const l = rs.map(r => Object.assign([{ transcript: r.text, confidence: 1 }], { isFinal: r.final }))
  return Object.assign(l, { item: (i: number) => l[i] }) as unknown as SpeechRecognitionResultList
}

afterEach(() => { vi.restoreAllMocks(); localStorage.clear() })

test("joins the final results only", () => {
  expect(pickTranscript(list({ text: " xin chào ", final: true }, { text: " bạn", final: false }))).toBe("xin chào")
  expect(pickTranscript(list({ text: "xin chào", final: true }, { text: "bạn nhé", final: true }))).toBe("xin chào bạn nhé")
  expect(pickTranscript(list({ text: "đang nói", final: false }))).toBe("")
  expect(pickTranscript(list())).toBe("")
  expect(pickTranscript(null)).toBe("")
})

test("shows the result being spoken", () => {
  expect(lastTranscript(list({ text: "xin chào", final: true }, { text: " bạn", final: false }))).toBe("bạn")
  expect(lastTranscript(list())).toBe("")
})

test("maps engine errors", () => {
  expect(voiceError("not-allowed")).toContain("micro")
  expect(voiceError("service-not-allowed")).toContain("micro")
  expect(voiceError("network")).toContain("kết nối")
  expect(voiceError("audio-capture")).toContain("micro")
  expect(voiceError("language-not-supported")).toContain("tiếng Việt")
  expect(voiceError("weird")).toContain("weird")
  expect(voiceError("no-speech")).toBe("") // the user said nothing: not an error to show
  expect(voiceError("aborted")).toBe("") // our own abort
})

test("finds the engine under either name", () => {
  const a = class {} as never
  const b = class {} as never
  expect(speechCtor({} as unknown as Window)).toBeNull()
  expect(speechCtor({ webkitSpeechRecognition: a } as unknown as Window)).toBe(a)
  expect(speechCtor({ SpeechRecognition: a, webkitSpeechRecognition: b } as unknown as Window)).toBe(a)
})

test("stores the opt-in only", () => {
  expect(loadVoice()).toBe(false)
  saveVoice(true)
  expect(localStorage.getItem(VOICE_KEY)).toBe("1")
  expect(loadVoice()).toBe(true)
  saveVoice(false)
  expect(localStorage.getItem(VOICE_KEY)).toBeNull()
  expect(loadVoice()).toBe(false)
})

test("a blocked storage is off, not a crash", () => {
  vi.spyOn(Storage.prototype, "getItem").mockImplementation(() => { throw new Error("denied") })
  vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => { throw new Error("denied") })
  expect(loadVoice()).toBe(false)
  expect(() => saveVoice(true)).not.toThrow()
})

test("reads the pane's speaking transitions", () => {
  expect(speakingOn({ tagent: "avatar-speaking", on: true })).toBe(true)
  expect(speakingOn({ tagent: "avatar-speaking", on: false })).toBe(false)
  expect(speakingOn({ tagent: "avatar-speaking", on: "yes" })).toBeUndefined()
  expect(speakingOn({ tagent: "gaze", x: 0, y: 0 })).toBeUndefined()
  expect(speakingOn(null)).toBeUndefined()
})
