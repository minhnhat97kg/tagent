import { afterEach, beforeEach, expect, test, vi } from "vitest"
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react"
import { AgentsPage } from "./AgentsPage"
import { enc } from "@/hooks/useRoute"

const mocks = vi.hoisted(() => ({ api: vi.fn(), send: vi.fn(), models: {} as Record<string, string[]> }))
vi.mock("@/api", () => ({ api: mocks.api, send: mocks.send }))
vi.mock("@/state", () => ({ useAppState: () => ({ state: { models: mocks.models, harnesses: ["pi", "claude", "codex", "Claude API"], efforts: { pi: ["off", "max"], claude: ["low", "medium", "high", "xhigh", "max"], codex: [], "Claude API": ["fast", "deep"] } } }) }))

const dev = { name: "dev", harness: "claude", model: "opus", effort: "medium", source: "repo", path: ".tasks/agents/dev.md", instructions: "# dev", running: 0, panes: [], usedBy: [] }
const lastBody = () => mocks.send.mock.calls.at(-1)?.[2]

beforeEach(() => {
  mocks.models = { claude: ["haiku", "opus"] }
  mocks.api.mockReset().mockImplementation(async (p: string) =>
    p.startsWith("/api/roles") ? [dev] : { path: "", limits: {}, when_exhausted: "block", providers: [], tiers: [{ name: "fast", usedBy: [], candidates: [], selected: "", reason: "" }] })
  mocks.send.mockReset().mockResolvedValue({})
})
afterEach(cleanup)

async function openDev() {
  fireEvent.click(await screen.findByRole("button", { name: /^dev/ }))
}

test("picking a tier hides the harness, effort and disables context", async () => {
  render(<AgentsPage dir="/repo" />)
  await openDev()
  fireEvent.change(screen.getByLabelText("Model"), { target: { value: "tier:fast" } })
  expect(screen.queryByLabelText("Harness")).toBeNull()
  expect(screen.queryByLabelText("Effort")).toBeNull()
  expect((screen.getByLabelText("Skills") as HTMLInputElement).disabled).toBe(true)

  fireEvent.click(screen.getByRole("button", { name: "Save" }))
  await waitFor(() => expect(mocks.send).toHaveBeenCalled())
  expect(mocks.send.mock.calls[0].slice(0, 2)).toEqual(["POST", "/api/roles?dir=" + enc("/repo")])
  expect(lastBody()).toMatchObject({ name: "dev", tier: "fast", harness: "", model: "", skills: null, mcp: null, tools: [], allow: [], deny: [] })
})

test("a tier works when the harness has no model list", async () => {
  mocks.models = {}
  render(<AgentsPage dir="/repo" />)
  await openDev()
  fireEvent.change(screen.getByLabelText("Model"), { target: { value: "tier:fast" } })
  expect(screen.queryByLabelText("Harness")).toBeNull()
  expect(screen.getByRole("option", { name: "fast" })).toBeTruthy()
})

test("switching back to a fixed model defaults the harness to claude", async () => {
  render(<AgentsPage dir="/repo" />)
  await openDev()
  fireEvent.change(screen.getByLabelText("Model"), { target: { value: "tier:fast" } })
  fireEvent.change(screen.getByLabelText("Model"), { target: { value: "haiku" } })
  expect((screen.getByLabelText("Harness") as HTMLSelectElement).value).toBe("claude")
  expect(Array.from(screen.getByLabelText("Harness").querySelectorAll("option")).map(o => o.textContent)).toEqual(["pi", "claude", "codex", "Claude API"])
  expect((screen.getByLabelText("Skills") as HTMLInputElement).disabled).toBe(false)
  fireEvent.click(screen.getByRole("button", { name: "Save" }))
  await waitFor(() => expect(mocks.send).toHaveBeenCalled())
  expect(lastBody()).toMatchObject({ tier: undefined, harness: "claude", model: "haiku" })
})

test("the list shows a tier role as tier <name>", async () => {
  mocks.api.mockReset().mockImplementation(async (p: string) =>
    p.startsWith("/api/roles") ? [{ ...dev, harness: "", model: "", tier: "fast" }] : { path: "", limits: {}, when_exhausted: "block", providers: [], tiers: [] })
  render(<AgentsPage dir="/repo" />)
  expect(await screen.findByText("tier fast")).toBeTruthy()
})

test("a fixed role offers the served list of its harness", async () => {
  render(<AgentsPage dir="/repo" />)
  await openDev()
  fireEvent.change(screen.getByLabelText("Harness"), { target: { value: "Claude API" } })
  const effort = Array.from(screen.getByLabelText("Effort").querySelectorAll("option")).map(o => o.textContent)
  expect(effort).toEqual(["default", "fast", "deep"])
  fireEvent.change(screen.getByLabelText("Harness"), { target: { value: "codex" } })
  expect((screen.getByLabelText("Effort") as HTMLSelectElement).disabled).toBe(true)
})

test("a tier role saves no effort, even one the fixed role had", async () => {
  render(<AgentsPage dir="/repo" />)
  await openDev()
  fireEvent.change(screen.getByLabelText("Model"), { target: { value: "tier:fast" } })
  fireEvent.click(screen.getByRole("button", { name: "Save" }))
  await waitFor(() => expect(mocks.send).toHaveBeenCalled())
  expect(lastBody()).toMatchObject({ tier: "fast", effort: "" })
})

test("a tier role shows the candidate picked now and why, with a link to Routing", async () => {
  const cand = { ref: "claude/haiku", state: "ok", why: "", effort: "low", until: null, threshold: null, used: null, selected: true, spilled: false }
  mocks.api.mockReset().mockImplementation(async (p: string) =>
    p.startsWith("/api/roles") ? [{ ...dev, harness: "", model: "", effort: "", tier: "fast" }]
      : { path: "", limits: {}, when_exhausted: "block", providers: [], harnesses: [], efforts: {}, roles: [], tiers: [{ name: "fast", usedBy: ["dev"], candidates: [cand], selected: "claude/haiku", reason: "first candidate with quota" }] })
  render(<AgentsPage dir="/repo" />)
  await openDev()
  expect(await screen.findByText(/claude\/haiku/)).toBeTruthy()
  expect(screen.getByText(/first candidate with quota/)).toBeTruthy()
  expect(screen.getByRole("link", { name: /routing/i }).getAttribute("href")).toBe("#/routing")
})

const library = { skills: [{ name: "a", source: "library" }, { name: "demo", source: "claude-user" }], servers: [{ name: "fs", command: "fs-mcp", approved: false }] }
function withLibrary(role: object) {
  mocks.api.mockReset().mockImplementation(async (p: string) =>
    p.startsWith("/api/roles") ? [role] : p === "/api/library" ? library : { path: "", limits: {}, when_exhausted: "block", providers: [], tiers: [] })
}

test("skills are checkboxes: harness default is unset, a list is exactly the checked items", async () => {
  withLibrary(dev)
  render(<AgentsPage dir="/repo" />)
  await openDev()
  const skills = screen.getByLabelText("Skills")
  expect((within(skills).getByRole("checkbox", { name: "Skills harness default" }) as HTMLInputElement).checked).toBe(true)
  expect(within(skills).queryByRole("checkbox", { name: "demo" })).toBeNull() // native skills cannot be picked
  fireEvent.click(within(skills).getByRole("checkbox", { name: "Skills harness default" })) // now a list, empty = none
  fireEvent.click(within(skills).getByRole("checkbox", { name: "a" }))
  expect(within(skills).getByText(/Applied:/).textContent).toContain("a")
  fireEvent.click(screen.getByRole("button", { name: "Save" }))
  await waitFor(() => expect(mocks.send).toHaveBeenCalled())
  expect(lastBody()).toMatchObject({ skills: ["a"], mcp: null })
})

test("a saved selection is checked again when the role is reopened", async () => {
  withLibrary({ ...dev, skills: ["a"], mcp: [] })
  render(<AgentsPage dir="/repo" />)
  await openDev()
  expect((within(screen.getByLabelText("Skills")).getByRole("checkbox", { name: "a" }) as HTMLInputElement).checked).toBe(true)
})

test("pi cannot pick MCP servers one by one", async () => {
  withLibrary({ ...dev, harness: "pi", model: "", effort: "" })
  render(<AgentsPage dir="/repo" />)
  await openDev()
  const mcp = screen.getByLabelText("MCP servers")
  expect((within(mcp).getByRole("checkbox", { name: "tagent" }) as HTMLInputElement).disabled).toBe(true)
  expect(within(mcp).getByText(/Pi cannot select MCP servers one by one/)).toBeTruthy()
})

test("an unapproved MCP server shows that it needs approval, and a name no longer in the library stays visible", async () => {
  withLibrary({ ...dev, mcp: ["fs", "gone"] })
  render(<AgentsPage dir="/repo" />)
  await openDev()
  const mcp = screen.getByLabelText("MCP servers")
  expect(within(mcp).getByText("needs approval")).toBeTruthy()
  expect(within(mcp).getByText("not in library")).toBeTruthy()
  expect((within(mcp).getByRole("checkbox", { name: "gone" }) as HTMLInputElement).checked).toBe(true)
})

test("a library that fails to load shows an error and the role still saves", async () => {
  mocks.api.mockReset().mockImplementation(async (p: string) =>
    p.startsWith("/api/roles") ? [dev] : p === "/api/library" ? Promise.reject(new Error("boom")) : { path: "", limits: {}, when_exhausted: "block", providers: [], tiers: [] })
  render(<AgentsPage dir="/repo" />)
  await openDev()
  expect(await screen.findByRole("alert")).toBeTruthy()
  fireEvent.change(screen.getByLabelText("Effort"), { target: { value: "high" } })
  fireEvent.click(screen.getByRole("button", { name: "Save" }))
  await waitFor(() => expect(mocks.send).toHaveBeenCalled())
  expect(lastBody()).toMatchObject({ name: "dev", effort: "high" })
})
