import { useEffect, type RefObject } from "react"
import { VOICE_MAX, speakingOn, speechCtor, transcript, voiceError, type VoiceEngine } from "@/lib/voice"

const END = 1500 // ms: stop() must deliver the final result; some engines never fire onend to say so
const NO_ENGINE = "Trình duyệt không hỗ trợ nhận giọng nói."
const NO_SECURE = "Cần HTTPS hoặc localhost để dùng micro."

// VoiceInput records for a pane, whose iframe is sandboxed without allow-same-origin and cannot ask for the
// microphone. The pane draws the button: {tagent:"mic",on} while it is held. The words go back as
// {tagent:"voice",text} for the pane's input; nothing is sent to the agent from here. It renders nothing.
export function VoiceInput({ frame }: { frame: RefObject<HTMLIFrameElement | null> }) {
  useEffect(() => {
    let engine: VoiceEngine | null = null
    let endT: number | undefined
    const post = (data: object) => frame.current?.contentWindow?.postMessage(data, "*")
    const status = (rec: boolean, error = "") => post({ tagent: "voice-status", rec, error })

    const finish = (error = "") => {
      engine = null
      clearTimeout(endT)
      status(false, error)
    }
    // Hidden tab, unmount, or the avatar talks: drop the recording; later results are ignored.
    const abort = () => {
      const x = engine
      if (!x) return
      finish()
      try { x.abort() } catch { /* already ended */ }
    }
    const start = () => {
      abort()
      const Ctor = speechCtor()
      if (!window.isSecureContext) return status(false, NO_SECURE)
      if (!Ctor) return status(false, NO_ENGINE)
      const x = new Ctor()
      x.lang = "vi-VN"
      x.interimResults = true
      x.continuous = true // a pause while the button is held must not end it
      x.onresult = e => { if (engine === x) post({ tagent: "voice", text: transcript(e.results).slice(0, VOICE_MAX) }) }
      x.onerror = e => { if (engine === x) finish(voiceError(e.error)) }
      x.onend = () => { if (engine === x) finish() }
      engine = x
      try {
        x.start()
        status(true)
      } catch {
        finish("Không bắt đầu được micro.")
      }
    }
    const stop = () => {
      const x = engine
      if (!x) return
      try { x.stop() } catch { return finish() }
      clearTimeout(endT)
      endT = window.setTimeout(abort, END)
    }

    // The pane's own messages only: the iframe's origin is opaque, so the window is the only thing to check.
    const onMessage = (e: MessageEvent) => {
      if (!frame.current?.contentWindow || e.source !== frame.current.contentWindow) return
      const d = e.data as { tagent?: unknown; on?: unknown } | null
      if (d?.tagent === "mic-hello") status(false)
      else if (d?.tagent === "mic") { if (d.on === true) start(); else stop() }
      else if (speakingOn(d)) abort() // never record the avatar's own voice
    }
    const hidden = () => { if (document.hidden) abort() }
    window.addEventListener("message", onMessage)
    document.addEventListener("visibilitychange", hidden)
    status(false) // the pane may have said hello before this listener existed
    return () => {
      window.removeEventListener("message", onMessage)
      document.removeEventListener("visibilitychange", hidden)
      abort()
    }
  }, [frame])
  return null
}
