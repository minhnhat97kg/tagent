import { useEffect, useRef, useState, type PointerEvent as ReactPointerEvent, type RefObject } from "react"
import { Mic, MicOff } from "lucide-react"
import { Button } from "@/components/ui/button"
import { VOICE_MAX, lastTranscript, loadVoice, pickTranscript, saveVoice, speakingOn, speechCtor, voiceError, type VoiceEngine } from "@/lib/voice"

// The mic runs here, in the parent page: the pane's iframe is sandboxed without allow-same-origin, so it cannot ask
// for the microphone. A press records one Vietnamese utterance, and only the final transcript crosses into the
// iframe. The pane posts {tagent:"avatar-speaking",on} so the mic is off while its own voice plays.
const NOTICE = "Giọng nói dùng engine của trình duyệt, có thể gửi âm thanh tới Google/Apple."
const HOLD = 400 // ms: a shorter press is a tap (toggle), a longer one is push-to-talk
const END = 1500 // ms: stop() must deliver the final result; some engines never fire onend to say so
const MAX_PAUSE = 60000 // a lost "on:false" (hush cancels without a reliable onend) must not disable the mic forever
const NO_ENGINE = "Trình duyệt không hỗ trợ nhận giọng nói."
const NO_SECURE = "Cần HTTPS hoặc localhost để dùng micro."

export function VoiceInput({ frame }: { frame: RefObject<HTMLIFrameElement | null> }) {
  const [on, setOn] = useState(loadVoice) // opt-in, persisted, but listening always needs a new gesture
  const [rec, setRec] = useState(false)
  const [line, setLine] = useState("")
  const [err, setErr] = useState("")
  const [speaking, setSpeaking] = useState(false)
  const box = useRef<HTMLDivElement>(null)
  const engine = useRef<VoiceEngine | null>(null)
  const enabled = useRef(on)
  const spoken = useRef(false) // the avatar is speaking, as last told by the pane
  const final = useRef("")
  const sent = useRef(true) // no text to send until start()
  const downAt = useRef(-1) // ms of the press; -1 when not pressed
  const skipClick = useRef(false)
  const endT = useRef<number | null>(null)
  const pauseT = useRef<number | null>(null)
  const secure = window.isSecureContext
  const ctor = speechCtor()

  useEffect(() => { enabled.current = on }, [on])

  // One recogniser per press: hand its final text over, once. Any other end (abort, error) arrives with sent set.
  const finish = (x: VoiceEngine) => {
    if (engine.current !== x) return
    engine.current = null
    if (endT.current !== null) { clearTimeout(endT.current); endT.current = null }
    setRec(false); setLine("")
    const text = final.current.trim().slice(0, VOICE_MAX)
    final.current = ""
    if (sent.current) return
    sent.current = true
    if (text) frame.current?.contentWindow?.postMessage({ tagent: "voice", text }, "*")
  }

  // Insecure context, hidden tab, unmount, or the avatar talks: drop the recording and send nothing.
  const abort = () => {
    const x = engine.current
    sent.current = true; final.current = ""
    if (endT.current !== null) { clearTimeout(endT.current); endT.current = null }
    engine.current = null
    setRec(false); setLine("")
    try { x?.abort() } catch { /* already ended */ }
  }

  const start = () => {
    if (engine.current || spoken.current || !enabled.current) return
    const Ctor = speechCtor()
    if (!Ctor) { setErr(NO_ENGINE); return }
    setErr("")
    const x = new Ctor()
    x.lang = "vi-VN" // Google on Chrome/Android, Apple on Safari: the same locale, the platform's engine
    x.interimResults = true // the live line while the user speaks
    x.continuous = false // one utterance per press
    final.current = ""; sent.current = false
    x.onresult = e => {
      if (engine.current !== x) return
      final.current = pickTranscript(e.results)
      setLine(lastTranscript(e.results))
    }
    x.onerror = e => {
      if (engine.current !== x) return
      setErr(voiceError(e.error))
      sent.current = true // an error is not a transcript
      finish(x)
    }
    x.onend = () => finish(x)
    engine.current = x
    try {
      x.start() // a user gesture is required; click/pointerdown provides it
      setRec(true)
    } catch {
      engine.current = null; sent.current = true
      setRec(false); setErr("Không bắt đầu được micro.")
    }
  }

  const stop = () => {
    const x = engine.current
    if (!x) return
    try { x.stop() } catch { finish(x); return }
    if (endT.current === null) endT.current = window.setTimeout(() => finish(x), END) // never leave the button recording
  }

  const down = (e: ReactPointerEvent<HTMLButtonElement>) => {
    if (e.pointerType === "mouse" && e.button !== 0) return
    if (engine.current) return // a second finger while recording changes nothing
    try { e.currentTarget.setPointerCapture(e.pointerId) } catch { /* jsdom, or a pointer already gone */ }
    downAt.current = performance.now()
    start()
  }

  // A release is followed by a click of the same gesture: consume it, or it would toggle the session at once.
  const consumeClick = () => {
    skipClick.current = true
    window.setTimeout(() => { skipClick.current = false }, HOLD) // in case this release sends no click at all
  }

  const up = () => {
    if (downAt.current < 0 || !engine.current) return
    const held = performance.now() - downAt.current >= HOLD
    downAt.current = -1
    consumeClick()
    if (held) stop() // push-to-talk: release sends; a tap keeps recording until the next tap
  }

  const click = () => {
    if (skipClick.current) { skipClick.current = false; return }
    downAt.current = -1
    if (!enabled.current) { enabled.current = true; setOn(true); saveVoice(true); setErr(""); return } // opt-in only
    if (engine.current) stop()
    else start()
  }

  const off = () => {
    abort()
    enabled.current = false; setOn(false); saveVoice(false); setErr("")
  }

  // The pane's own messages only: the iframe's origin is opaque, so the window is the only thing to check.
  useEffect(() => {
    const onMessage = (e: MessageEvent) => {
      const talking = speakingOn(e.data)
      if (talking === undefined || !frame.current?.contentWindow || e.source !== frame.current.contentWindow) return
      spoken.current = talking
      setSpeaking(talking)
      if (pauseT.current !== null) { clearTimeout(pauseT.current); pauseT.current = null }
      if (!talking) return
      abort() // never record the avatar's own voice (best effort: Web Speech has no echo cancellation control)
      pauseT.current = window.setTimeout(() => { spoken.current = false; setSpeaking(false) }, MAX_PAUSE)
    }
    window.addEventListener("message", onMessage)
    return () => {
      window.removeEventListener("message", onMessage)
      if (pauseT.current !== null) clearTimeout(pauseT.current)
    }
  }, [frame])

  useEffect(() => {
    const hidden = () => { if (document.hidden) abort() }
    document.addEventListener("visibilitychange", hidden)
    const io = typeof IntersectionObserver === "undefined" ? null : new IntersectionObserver(es => { if (!es[0]?.isIntersecting) abort() })
    if (io && box.current) io.observe(box.current)
    return () => {
      document.removeEventListener("visibilitychange", hidden)
      io?.disconnect()
      abort()
    }
  }, []) // abort reads refs only

  const blocked = !secure ? NO_SECURE : !ctor ? NO_ENGINE : speaking ? "Đợi trợ lý nói xong…" : ""
  const hint = err || (rec && !line ? "Đang nghe…" : line) || blocked || NOTICE
  return <div ref={box} className="pointer-events-none absolute inset-0 z-10">
    {/* Next to the gaze button (right-[88px]), in line with the pane's own #cfg buttons: 34px, 6px apart. */}
    <button type="button" onClick={click} onPointerDown={down} onPointerUp={up} onPointerCancel={() => { if (engine.current) abort() }}
      disabled={!!blocked} aria-pressed={rec} aria-label={rec ? "Dừng ghi" : on ? "Nhấn để nói" : "Bật micro"} title={blocked || (rec ? "Chạm để dừng và gửi" : "Nhấn giữ để nói, hoặc chạm để bật/tắt micro")}
      className={`pointer-events-auto absolute right-[128px] top-1.5 flex size-[34px] touch-none items-center justify-center rounded-full border border-[#333] disabled:opacity-50 ${rec ? "animate-pulse bg-red-600 text-white" : on ? "bg-brand text-white" : "bg-black/60 text-[#e4e4e7]"}`}>
      {on ? <Mic className="size-4" /> : <MicOff className="size-4" />}
    </button>
    <div className="pointer-events-auto absolute right-2 top-[84px] flex max-w-[calc(100%-1rem)] items-center gap-1 rounded-md border bg-background/90 p-1 shadow-sm backdrop-blur">
      <span className="min-w-0 truncate px-1 text-xs text-muted-foreground" title={hint}>{hint}</span>
      {on && <Button size="xs" variant="ghost" onClick={off} title="Tắt micro và quên lựa chọn">Tắt</Button>}
    </div>
  </div>
}
