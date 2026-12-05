import { useEffect, useRef, useState, type RefObject } from "react"
import { Eye, EyeOff } from "lucide-react"
import { Button } from "@/components/ui/button"
import { calibrate, loadCal, resetCal, saveCal, toGaze, type Cal, type Point, type Sample } from "@/lib/gaze"
import { cluster_detections, instantiate_detection_memory, run_cascade, unpack_cascade, type ClassifyRegion, type Detection } from "@/lib/pico.js"

// GazeCamera runs face detection in the parent page: the pane's iframe has no allow-same-origin, so it cannot ask
// for the camera. Frames stay here; only the face position crosses into the iframe as {tagent:"gaze",x,y}.
const DOTS = [
  { key: "c", label: "centre", left: "50%", top: "50%" },
  { key: "l", label: "left", left: "18%", top: "50%" },
  { key: "r", label: "right", left: "82%", top: "50%" },
  { key: "t", label: "top", left: "50%", top: "18%" },
  { key: "b", label: "bottom", left: "50%", top: "82%" },
] as const
const FACE_SCORE = 50
const orientation = () => window.screen.orientation?.type || "default"
const median = (xs: number[]) => [...xs].sort((a, b) => a - b)[Math.floor(xs.length / 2)]!
const medianSample = (xs: Sample[]): Sample => ({
  u: median(xs.map(s => s.u)),
  v: median(xs.map(s => s.v)),
  s: median(xs.map(s => s.s)),
})
const problem = (e: unknown) => {
  const name = (e as { name?: string })?.name
  if (name === "NotAllowedError") return "Camera permission denied."
  if (name === "NotFoundError") return "No camera found."
  return (e as Error)?.message || String(e)
}

export function GazeCamera({ frame }: { frame: RefObject<HTMLIFrameElement | null> }) {
  const [on, setOn] = useState(false)
  const [err, setErr] = useState("")
  const [note, setNote] = useState("")
  const [orient, setOrient] = useState(orientation)
  const [cal, setCal] = useState<Cal | null>(() => loadCal(orientation()))
  const [calibrating, setCalibrating] = useState(false)
  const [step, setStep] = useState(0)
  const [busy, setBusy] = useState(false)
  const box = useRef<HTMLDivElement>(null)
  const video = useRef<HTMLVideoElement>(null)
  const canvas = useRef<HTMLCanvasElement>(null)
  const stream = useRef<MediaStream | null>(null)
  const timer = useRef<number | null>(null)
  const run = useRef(0)
  const starting = useRef(false)
  const onRef = useRef(on)
  const calibratingRef = useRef(calibrating)
  const calRef = useRef(cal)
  const points = useRef<Partial<Record<Point, Sample>>>({})
  const frames = useRef<Sample[]>([])
  const classify = useRef<ClassifyRegion | null>(null)
  const memory = useRef<((dets: Detection[]) => Detection[]) | null>(null)

  useEffect(() => { onRef.current = on }, [on])
  useEffect(() => { calibratingRef.current = calibrating }, [calibrating])
  useEffect(() => { calRef.current = cal }, [cal])

  // A tablet's camera moves with the screen, so its calibration belongs to the orientation.
  useEffect(() => { setCal(loadCal(orient)) }, [orient])
  useEffect(() => {
    const o = window.screen.orientation
    if (!o?.addEventListener) return
    const changed = () => setOrient(orientation())
    o.addEventListener("change", changed)
    return () => o.removeEventListener("change", changed)
  }, [])

  const stop = () => {
    run.current++
    if (timer.current !== null) { clearInterval(timer.current); timer.current = null }
    stream.current?.getTracks().forEach(t => t.stop())
    stream.current = null
    if (video.current) video.current.srcObject = null
    frames.current = []
  }

  const start = async () => {
    if (stream.current || starting.current) return
    const id = ++run.current
    starting.current = true
    setErr(""); setNote("")
    try {
      if (!navigator.mediaDevices?.getUserMedia) throw new Error("The camera needs HTTPS.")
      const media = await navigator.mediaDevices.getUserMedia({ video: { facingMode: "user", width: { ideal: 320 } }, audio: false })
      stream.current = media // from here stop() can release it, including when the detector fails to load
      if (id !== run.current || !onRef.current) { stop(); return } // stopped while starting
      const bytes = await fetch("/facefinder").then(r => { if (!r.ok) throw new Error(`Face detector did not load (HTTP ${r.status}).`); return r.arrayBuffer() })
      if (id !== run.current || !onRef.current) { stop(); return }
      if (!classify.current) {
        classify.current = unpack_cascade(new Uint8Array(bytes))
        memory.current = instantiate_detection_memory(5)
      }
      const v = video.current
      if (!v) throw new Error("No video element.")
      v.srcObject = media
      await v.play()
      if (id !== run.current) { stop(); return }
      timer.current = window.setInterval(tick, 100)
    } catch (e) {
      if (id === run.current) { setErr(problem(e)); setOn(false); onRef.current = false; stop() }
    } finally { starting.current = false }
  }

  const tick = () => {
    const v = video.current, c = canvas.current
    if (!v || !c || !stream.current || !classify.current || v.readyState < 2) return
    const w = 320
    const h = Math.max(1, Math.round(w * v.videoHeight / v.videoWidth))
    if (c.width !== w || c.height !== h) { c.width = w; c.height = h }
    const ctx = c.getContext("2d", { willReadFrequently: true })
    if (!ctx) return
    ctx.drawImage(v, 0, 0, w, h)
    const rgba = ctx.getImageData(0, 0, w, h).data
    const pixels = new Uint8Array(w * h)
    for (let i = 0, j = 0; i < pixels.length; i++, j += 4) pixels[i] = (rgba[j]! * 77 + rgba[j + 1]! * 150 + rgba[j + 2]! * 29) >> 8
    const dets = run_cascade({ pixels, nrows: h, ncols: w, ldim: w }, classify.current, {
      shiftfactor: 0.1, minsize: Math.round(h * 0.15), maxsize: Math.round(h * 0.9), scalefactor: 1.2,
    })
    const faces = cluster_detections(memory.current?.(dets) ?? dets, 0.2)
    const best = faces.reduce<Detection | null>((a, b) => !a || b[3] > a[3] ? b : a, null)
    if (!best || best[3] <= FACE_SCORE) return
    const sample = { u: best[1] / w, v: best[0] / h, s: best[2] / h }
    if (calibratingRef.current) { frames.current.push(sample); frames.current = frames.current.slice(-30); return }
    const g = toGaze(sample, calRef.current)
    frame.current?.contentWindow?.postMessage({ tagent: "gaze", x: g.x, y: g.y }, "*")
  }

  useEffect(() => {
    if (!on) return
    onRef.current = true
    void start()
    const visible = () => { if (document.hidden) stop(); else void start() }
    document.addEventListener("visibilitychange", visible)
    const io = typeof IntersectionObserver === "undefined" ? null : new IntersectionObserver(entries => {
      if (!onRef.current) return
      if (entries[0]?.isIntersecting && !document.hidden) void start()
      else stop()
    })
    if (io && box.current) io.observe(box.current)
    return () => { document.removeEventListener("visibilitychange", visible); io?.disconnect(); stop() }
  }, [on]) // start and stop read refs, so they are stable enough for this effect

  const toggle = () => {
    const next = !on
    setOn(next); onRef.current = next
    if (next) void start() // call getUserMedia from this click, before the effect repeats the guarded start
    else { setCalibrating(false); calibratingRef.current = false; setStep(0) }
  }
  const beginCalibration = () => {
    points.current = {}; frames.current = []; setStep(0); setNote("")
    setCalibrating(true); calibratingRef.current = true
  }
  const cancelCalibration = () => {
    setCalibrating(false); calibratingRef.current = false; setStep(0); setNote(""); frames.current = []
  }
  const capture = async () => {
    if (!stream.current) { setNote("Turn the camera on first."); return }
    const dot = DOTS[step]!
    setBusy(true); setNote(""); frames.current = []
    await new Promise(r => setTimeout(r, 1000))
    setBusy(false)
    const seen = frames.current.slice(-10)
    frames.current = []
    if (seen.length < 3) { setNote("No face seen. Move your head toward the dot and keep looking at the avatar."); return }
    points.current[dot.key] = medianSample(seen)
    if (step < DOTS.length - 1) {
      setStep(step + 1)
      setNote(`${dot.label} saved.`)
      return
    }
    const next = calibrate(points.current as Record<Point, Sample>)
    if (!next) { setNote("Those points are too close together. Move your head further toward each dot and capture again."); return }
    saveCal(orient, next); setCal(next); calRef.current = next
    setCalibrating(false); calibratingRef.current = false; setStep(0); setNote("Calibration saved.")
  }
  const reset = () => { resetCal(orient); setCal(null); calRef.current = null; setNote("Calibration reset for this orientation.") }

  const dot = DOTS[step]!
  return <>
    <div ref={box} className="pointer-events-none absolute inset-0 z-10">
      {/* An icon in line with the assistant pane's two corner buttons (examples/panes/assistant.html #cfg: 34px, 6px apart). */}
      <button type="button" onClick={toggle} aria-label={on ? "Camera off" : "Look at me"} title={on ? "Camera off" : "Look at me: use the camera to make the avatar look at you"} aria-pressed={on}
        className={`pointer-events-auto absolute right-[88px] top-1.5 flex size-[34px] items-center justify-center rounded-full border border-[#333] ${on ? "bg-brand text-white" : "bg-black/60 text-[#e4e4e7]"}`}>
        {on ? <Eye className="size-4" /> : <EyeOff className="size-4" />}
      </button>
      {((on && !calibrating) || err || note) && <div className="pointer-events-auto absolute right-2 top-12 flex max-w-[calc(100%-1rem)] items-center gap-1 rounded-md border bg-background/90 p-1 shadow-sm backdrop-blur">
        {on && !calibrating && <>
          <Button size="xs" variant="outline" onClick={beginCalibration} title="Move your head toward five dots so the avatar can follow it">Calibrate</Button>
          <Button size="xs" variant="ghost" onClick={reset} title="Forget the calibration for this orientation">Reset</Button>
        </>}
        {(err || note) && <span className="min-w-0 truncate px-1 text-xs text-muted-foreground" title={err || note}>{err || note}</span>}
      </div>}
    </div>
    {calibrating && <div className="absolute inset-0 z-20 bg-background/85" role="dialog" aria-modal="true" aria-label="Gaze calibration">
      <p className="absolute left-1/2 top-4 w-[min(90%,28rem)] -translate-x-1/2 text-center text-sm">
        Move your head toward the highlighted <b>{dot.label}</b> dot and keep looking at the avatar, then tap Capture.
      </p>
      {note && <p className="absolute left-1/2 top-16 w-[min(90%,28rem)] -translate-x-1/2 text-center text-xs text-muted-foreground">{note}</p>}
      {DOTS.map((d, i) => <span key={d.key} aria-hidden className={`absolute size-5 -translate-x-1/2 -translate-y-1/2 rounded-full border-2 ${i === step ? "border-primary bg-primary" : "border-muted-foreground/50 bg-background"}`} style={{ left: d.left, top: d.top }} />)}
      <div className="absolute bottom-3 left-1/2 flex -translate-x-1/2 gap-2">
        <Button size="sm" onClick={() => void capture()} disabled={busy}>{busy ? "Reading…" : `Capture ${step + 1}/${DOTS.length}`}</Button>
        <Button size="sm" variant="outline" onClick={cancelCalibration} disabled={busy}>Cancel</Button>
      </div>
    </div>}
    {/* Mirrored preview while calibrating; otherwise 1px, not display:none, so WebKit keeps decoding. */}
    <video ref={video} aria-hidden className={`pointer-events-none absolute ${calibrating ? "bottom-14 right-2 z-30 w-32 -scale-x-100 rounded-md border shadow" : "left-0 top-0 size-px opacity-0"}`} playsInline muted />
    <canvas ref={canvas} className="hidden" />
  </>
}
