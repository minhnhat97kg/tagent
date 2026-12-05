// The microphone runs in the parent page: a pane's iframe is sandboxed without allow-same-origin, so it cannot use
// the Web Speech API or ask for the mic. The parent posts only the final transcript in, as {tagent:"voice",text}.
// The platform engine (Google on Chrome/Android, Apple on Safari) may send the audio to that vendor; nothing here
// runs on-device, and there is no wake word or VAD: the user presses the button.
export const VOICE_KEY = "tagent.voice" // only the opt-in; a stored flag never starts listening without a new gesture
export const VOICE_MAX = 2000 // the longest line a pane may receive

// lib.dom has the results and events but not the recogniser itself, so name the parts the page uses.
export type VoiceEngine = {
  lang: string
  interimResults: boolean
  continuous: boolean
  start: () => void
  stop: () => void
  abort: () => void
  onresult: ((e: SpeechRecognitionEvent) => void) | null
  onerror: ((e: SpeechRecognitionErrorEvent) => void) | null
  onend: (() => void) | null
}
export type VoiceCtor = new () => VoiceEngine

// Chrome/Android exposes it as webkitSpeechRecognition; Safari has both names on recent versions.
export function speechCtor(win: Window | typeof globalThis = window): VoiceCtor | null {
  const w = win as unknown as { SpeechRecognition?: VoiceCtor; webkitSpeechRecognition?: VoiceCtor }
  return w.SpeechRecognition ?? w.webkitSpeechRecognition ?? null
}

// The final results joined: interim ones are still changing, so only what the engine settled on is sent.
export function pickTranscript(results: SpeechRecognitionResultList | null | undefined): string {
  let text = ""
  for (let i = 0; i < (results?.length ?? 0); i++) {
    const r = results![i]
    if (r?.isFinal) text += " " + (r[0]?.transcript ?? "")
  }
  return text.replace(/\s+/g, " ").trim()
}

// The last result, final or not: what the user is saying right now, for the live line.
export function lastTranscript(results: SpeechRecognitionResultList | null | undefined): string {
  const i = (results?.length ?? 0) - 1
  return i < 0 ? "" : (results![i]?.[0]?.transcript ?? "").trim()
}

// A message for the user, or "" when the engine ending quietly is the normal case (no speech, our own abort).
export function voiceError(code: string): string {
  switch (code) {
    case "not-allowed":
    case "service-not-allowed": return "Chưa được phép dùng micro: hãy cho phép micro trong trình duyệt."
    case "audio-capture": return "Không tìm thấy micro."
    case "network": return "Không kết nối được dịch vụ nhận giọng nói."
    case "language-not-supported": return "Trình duyệt không nhận tiếng Việt."
    case "no-speech":
    case "aborted": return ""
    default: return `Lỗi nhận giọng nói (${code}).`
  }
}

// Private mode or a blocked storage: off, and the pane still works.
export function loadVoice(): boolean {
  try { return localStorage.getItem(VOICE_KEY) === "1" } catch { return false }
}

export function saveVoice(on: boolean) {
  try {
    if (on) localStorage.setItem(VOICE_KEY, "1")
    else localStorage.removeItem(VOICE_KEY)
  } catch { /* private mode */ }
}

// The pane says when the avatar starts and stops talking, so the mic never records its own speech.
export function speakingOn(data: unknown): boolean | undefined {
  const d = data as { tagent?: unknown; on?: unknown } | null
  if (!d || d.tagent !== "avatar-speaking" || typeof d.on !== "boolean") return undefined
  return d.on
}
