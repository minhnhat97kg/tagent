import { expect, test } from "vitest"
import { speakingOn, speechCtor, transcript, voiceError } from "./voice"

// Minimal SpeechRecognitionResultList: length and index access, which is all the helpers read.
const list = (...rs: { text: string; final: boolean }[]) => {
  const l = rs.map(r => Object.assign([{ transcript: r.text, confidence: 1 }], { isFinal: r.final }))
  return Object.assign(l, { item: (i: number) => l[i] }) as unknown as SpeechRecognitionResultList
}

test("joins every result", () => {
  expect(transcript(list({ text: " xin chào ", final: true }, { text: " bạn", final: false }))).toBe("xin chào bạn")
  expect(transcript(list())).toBe("")
  expect(transcript(null)).toBe("")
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

test("reads the pane's speaking transitions", () => {
  expect(speakingOn({ tagent: "avatar-speaking", on: true })).toBe(true)
  expect(speakingOn({ tagent: "avatar-speaking", on: false })).toBe(false)
  expect(speakingOn({ tagent: "avatar-speaking", on: "yes" })).toBeUndefined()
  expect(speakingOn({ tagent: "gaze", x: 0, y: 0 })).toBeUndefined()
  expect(speakingOn(null)).toBeUndefined()
})
