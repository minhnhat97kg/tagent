import { cleanup, fireEvent, render, screen } from "@testing-library/react"
import { afterEach, expect, test, vi } from "vitest"
import { AgentsPanel } from "./AgentsPanel"
import type { Agent } from "@/types"

afterEach(() => { cleanup(); localStorage.clear(); vi.unstubAllGlobals() })

const agent = (pane: string, name: string, project: string, status = "idle") =>
  ({ pane, name, project, status, agent: "claude", path: "/" + project, session: "", window: "", prompt: "" }) as Agent

test("task groups start folded with avatars, others stay listed, and both folds are remembered", () => {
  vi.stubGlobal("matchMedia", () => ({ matches: false, addEventListener: () => {}, removeEventListener: () => {} }))
  vi.stubGlobal("ResizeObserver", class { observe() {} disconnect() {} })
  const list = [agent("%1", "worker-7", "one", "waiting"), agent("%2", "other", "two")]
  const panel = () => render(<AgentsPanel ordered={list} byTask onToggleTask={() => {}} onSelect={() => {}} />)
  panel()
  expect(screen.getByText("other")).toBeTruthy() // no task: listed as before
  expect(screen.queryByText("worker-7")).toBeNull()
  expect(screen.getByRole("img", { name: "worker-7: waiting" })).toBeTruthy()
  fireEvent.click(screen.getByRole("button", { name: /^Task #7/ }))
  expect(screen.getByText("worker-7")).toBeTruthy()
  fireEvent.click(screen.getByRole("button", { name: /^one/ }))
  expect(screen.queryByRole("button", { name: /^Task #7/ })).toBeNull()
  cleanup()
  panel()
  fireEvent.click(screen.getByRole("button", { name: /^one/, expanded: false }))
  expect(screen.getByRole("button", { name: "Task #7", expanded: true })).toBeTruthy()
})
