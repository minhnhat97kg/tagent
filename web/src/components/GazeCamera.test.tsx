import { afterEach, expect, test, vi } from "vitest"
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react"
import { GazeCamera } from "./GazeCamera"

const track = { stop: vi.fn() }
const media = { getTracks: () => [track] } as unknown as MediaStream

afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
  Reflect.deleteProperty(navigator, "mediaDevices")
  track.stop.mockReset()
})

test("a detector load failure still stops the camera stream", async () => {
  Object.defineProperty(navigator, "mediaDevices", { configurable: true, value: { getUserMedia: vi.fn().mockResolvedValue(media) } })
  vi.stubGlobal("fetch", vi.fn().mockResolvedValue({ ok: false, status: 500 }))
  render(<GazeCamera frame={{ current: null }} />)
  fireEvent.click(screen.getByRole("button", { name: "Look at me" }))
  await waitFor(() => expect(track.stop).toHaveBeenCalled())
  await waitFor(() => expect(screen.getByRole("button", { name: "Look at me" })).toBeTruthy())
})
