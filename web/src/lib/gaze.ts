// Gaze calibration: pico.js reports the face centre and size in the camera frame, not where the eyes look.
// Each calibration point therefore records the head position while the user faces that dot on screen.
export type Sample = { u: number; v: number; s: number } // face centre and size, normalized to the frame
export type Point = "c" | "l" | "r" | "t" | "b"
export type Cal = Record<Point, Sample>
export type Gaze = { x: number; y: number } // +1 right and +1 up as the user sees it

const MIN_SPAN = 0.05 // the dots must move the face by this much, or the mapping divides by noise
const clamp = (n: number) => {
  const v = Math.max(-1, Math.min(1, n))
  return v === 0 ? 0 : v // no -0 in messages or equality checks
}
const finite = (n: unknown): n is number => typeof n === "number" && Number.isFinite(n)
const sample = (s: unknown): s is Sample => {
  const o = s as Sample
  return !!o && finite(o.u) && finite(o.v) && finite(o.s)
}

export function calibrate(points: Record<Point, Sample>): Cal | null {
  if (!Object.values(points).every(sample)) return null
  if (Math.abs(points.r.u - points.l.u) < MIN_SPAN || Math.abs(points.t.v - points.b.v) < MIN_SPAN) return null
  return points
}

export function toGaze(s: Sample, cal: Cal | null): Gaze {
  if (!cal) return { x: clamp(-(s.u - 0.5) * 2), y: clamp(-(s.v - 0.5) * 2) }
  return {
    // the denominator's sign carries the mirroring of the camera feed
    x: clamp((s.u - cal.c.u) * 2 / (cal.r.u - cal.l.u)),
    y: clamp((s.v - cal.c.v) * 2 / (cal.t.v - cal.b.v)),
  }
}

export const calKey = (orientation: string) => `tagent.gaze.${orientation || "default"}`

export function loadCal(orientation: string): Cal | null {
  try {
    const raw = localStorage.getItem(calKey(orientation))
    if (!raw) return null
    const v = JSON.parse(raw) as Record<Point, unknown>
    return calibrate({ c: v.c as Sample, l: v.l as Sample, r: v.r as Sample, t: v.t as Sample, b: v.b as Sample })
  } catch { return null }
}

export function saveCal(orientation: string, cal: Cal) {
  try { localStorage.setItem(calKey(orientation), JSON.stringify(cal)) } catch { /* private mode, quota */ }
}

export function resetCal(orientation: string) {
  try { localStorage.removeItem(calKey(orientation)) } catch { /* private mode */ }
}
