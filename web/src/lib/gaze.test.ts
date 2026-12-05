import { afterEach, expect, test } from "vitest"
import { calibrate, loadCal, resetCal, saveCal, toGaze, type Cal, type Point, type Sample } from "./gaze"

afterEach(() => localStorage.clear())

const s = (u: number, v = 0.5, size = 0.3): Sample => ({ u, v, s: size })
const points = (l: number, r: number, t: number, b: number): Record<Point, Sample> => ({ c: s(0.5, 0.5), l: s(l), r: s(r), t: s(0.5, t), b: s(0.5, b) })
const cal = (l: number, r: number, t: number, b: number) => calibrate(points(l, r, t, b)) as Cal

test("centre maps to zero", () => {
  const c = cal(0.3, 0.7, 0.25, 0.75)
  expect(toGaze(s(0.5), c)).toEqual({ x: 0, y: 0 })
})

test("mirrored and unmirrored feeds give the same gaze", () => {
  const mirrored = cal(0.7, 0.3, 0.25, 0.75)
  const plain = cal(0.3, 0.7, 0.25, 0.75)
  expect(toGaze(s(0.3), mirrored).x).toBeCloseTo(1)
  expect(toGaze(s(0.7), plain).x).toBeCloseTo(1)
  expect(toGaze(s(0.7), mirrored).x).toBeCloseTo(-1)
  expect(toGaze(s(0.3), plain).x).toBeCloseTo(-1)
})

test("values clamp and default to the raw camera without calibration", () => {
  const c = cal(0.4, 0.6, 0.4, 0.6)
  expect(toGaze(s(0.9), c)).toEqual({ x: 1, y: 0 })
  expect(toGaze(s(0.1, 0.9), c)).toEqual({ x: -1, y: -1 })
  expect(toGaze(s(0.2, 0.2), null)).toEqual({ x: 0.6, y: 0.6 })
  expect(toGaze(s(0, 1), null)).toEqual({ x: 1, y: -1 })
})

test("degenerate samples are rejected", () => {
  expect(calibrate(points(0.5, 0.52, 0.25, 0.75))).toBeNull()
  expect(calibrate(points(0.3, 0.7, 0.5, 0.52))).toBeNull()
  expect(calibrate({ ...points(0.3, 0.7, 0.25, 0.75), b: { u: Number.NaN, v: 0.75, s: 0.3 } })).toBeNull()
})

test("corrupt storage falls back", () => {
  localStorage.setItem("tagent.gaze.portrait-primary", "{")
  expect(loadCal("portrait-primary")).toBeNull()
  localStorage.setItem("tagent.gaze.portrait-primary", JSON.stringify({ c: { u: 0.5 } }))
  expect(loadCal("portrait-primary")).toBeNull()
})

test("reset removes only the current orientation", () => {
  saveCal("portrait-primary", cal(0.3, 0.7, 0.25, 0.75))
  saveCal("landscape-primary", cal(0.3, 0.7, 0.25, 0.75))
  resetCal("portrait-primary")
  expect(loadCal("portrait-primary")).toBeNull()
  expect(loadCal("landscape-primary")).not.toBeNull()
})
