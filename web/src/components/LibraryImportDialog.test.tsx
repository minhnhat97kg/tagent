import { afterEach, beforeEach, expect, test, vi } from "vitest"
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react"
import { LibraryImportDialog } from "./LibraryImportDialog"

const mocks = vi.hoisted(() => ({ api: vi.fn(), post: vi.fn() }))
vi.mock("@/api", () => ({ api: mocks.api, post: mocks.post }))
vi.mock("sonner", () => ({ toast: { success: vi.fn(), error: vi.fn() } }))

const candidates = [
  { kind: "skill", name: "demo", source: "claude-user", exists: false },
  { kind: "skill", name: "old", source: "claude-user", exists: true },
  { kind: "skill", name: "bad", source: "claude-user", exists: false, error: "skill name \"bad name\": use letters" },
  { kind: "mcp", name: "fs", source: "claude-project", exists: false, command: "fs-mcp" },
]

beforeEach(() => {
  mocks.api.mockReset().mockResolvedValue({ candidates, warnings: ["~/.claude.json is not valid JSON; its MCP servers were skipped"] })
  mocks.post.mockReset().mockResolvedValue({ results: [{ kind: "skill", name: "demo", status: "imported" }] })
})
afterEach(cleanup)

test("lists skills only, locks names already in the library until Replace is ticked", async () => {
  render(<LibraryImportDialog kind="skill" open onOpenChange={() => {}} onImported={() => {}} />)
  expect(await screen.findByRole("checkbox", { name: "demo" })).toBeTruthy()
  expect(screen.queryByRole("checkbox", { name: "fs" })).toBeNull()
  expect((screen.getByRole("checkbox", { name: "old" }) as HTMLInputElement).disabled).toBe(true)
  expect((screen.getByRole("checkbox", { name: "bad" }) as HTMLInputElement).disabled).toBe(true)
  expect(screen.getByText(/not valid JSON/)).toBeTruthy()
  fireEvent.click(screen.getByRole("checkbox", { name: "Replace existing" }))
  expect((screen.getByRole("checkbox", { name: "old" }) as HTMLInputElement).disabled).toBe(false)
})

test("imports the ticked items with names only, never paths", async () => {
  const done = vi.fn()
  render(<LibraryImportDialog kind="skill" open onOpenChange={() => {}} onImported={done} />)
  fireEvent.click(await screen.findByRole("checkbox", { name: "demo" }))
  fireEvent.click(screen.getByRole("button", { name: "Import 1" }))
  await waitFor(() => expect(mocks.post).toHaveBeenCalled())
  expect(mocks.post).toHaveBeenCalledWith("/api/library/import", { items: [{ kind: "skill", name: "demo" }], replace: false })
  await waitFor(() => expect(done).toHaveBeenCalled())
})

test("an MCP import says it is unapproved and shows the command", async () => {
  render(<LibraryImportDialog kind="mcp" open onOpenChange={() => {}} onImported={() => {}} />)
  expect(await screen.findByRole("checkbox", { name: "fs" })).toBeTruthy()
  expect(screen.getByText(/stays unapproved until you approve it/)).toBeTruthy()
  expect(screen.getByText("fs-mcp")).toBeTruthy()
})
