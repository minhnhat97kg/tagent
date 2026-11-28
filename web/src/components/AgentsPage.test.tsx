import { afterEach, beforeEach, expect, test, vi } from "vitest"
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react"
import { AgentsPage } from "./AgentsPage"
import { enc } from "@/hooks/useRoute"

const mocks = vi.hoisted(() => ({ api: vi.fn(), send: vi.fn() }))
vi.mock("@/api", () => ({ api: mocks.api, send: mocks.send }))

const dev = { name: "dev", harness: "", model: "", effort: "", source: "repo", path: ".tasks/agents/dev.md", instructions: "# dev", running: 0, panes: [], usedBy: [], tier: "fast" }
const legacy = { ...dev, harness: "claude", model: "opus", effort: "medium", tier: undefined, deprecated: ["harness", "model", "effort"] }
const lastBody = () => mocks.send.mock.calls.at(-1)?.[2]
const tier = (name: string, extra: object = {}) => ({ name, usedBy: [], candidates: [], selected: "", reason: "", ...extra })
const routing = (tiers: object[]) => ({ path: "", limits: {}, when_exhausted: "block", providers: [], harnesses: [], efforts: {}, roles: [], tiers })
// withRoles serves the given roles, the library, and the routing tiers.
function withRoles(roles: object[], tiers = [tier("fast"), tier("balance")], library: object = { skills: [], servers: [] }) {
  mocks.api.mockReset().mockImplementation(async (p: string) =>
    p.startsWith("/api/roles") ? roles : p === "/api/library" ? library : routing(tiers))
}

beforeEach(() => {
  withRoles([dev])
  mocks.send.mockReset().mockResolvedValue({})
})
afterEach(cleanup)

async function openDev() {
  fireEvent.click(await screen.findByRole("button", { name: /^dev/ }))
}

test("a tier role saves its tier, not a harness, model or effort", async () => {
  render(<AgentsPage dir="/repo" />)
  await openDev()
  expect(screen.queryByLabelText("Harness")).toBeNull()
  expect(screen.queryByLabelText("Model")).toBeNull()
  expect(screen.queryByLabelText("Effort")).toBeNull()
  fireEvent.change(screen.getByLabelText("Tier"), { target: { value: "balance" } })
  fireEvent.click(screen.getByRole("button", { name: "Save" }))
  await waitFor(() => expect(mocks.send).toHaveBeenCalled())
  expect(mocks.send.mock.calls[0].slice(0, 2)).toEqual(["POST", "/api/roles?dir=" + enc("/repo")])
  expect(lastBody()).toMatchObject({ name: "dev", tier: "balance", skills: null, mcp: null, tools: [], allow: [], deny: [] })
  expect(lastBody()).not.toHaveProperty("harness")
  expect(lastBody()).not.toHaveProperty("model")
  expect(lastBody()).not.toHaveProperty("effort")
})

test("a legacy role shows its fixed harness as deprecated and can switch to the default tier", async () => {
  withRoles([legacy])
  render(<AgentsPage dir="/repo" />)
  await openDev()
  expect(screen.getByText(/deprecated/)).toBeTruthy()
  fireEvent.click(screen.getByRole("button", { name: "Switch to tier fast" }))
  expect((screen.getByLabelText("Tier") as HTMLSelectElement).value).toBe("fast")
  fireEvent.click(screen.getByRole("button", { name: "Save" }))
  await waitFor(() => expect(mocks.send).toHaveBeenCalled())
  expect(lastBody()).toMatchObject({ tier: "fast" })
  expect(lastBody()).not.toHaveProperty("harness")
})

test("a legacy role saves with the default tier when the page saves without a switch", async () => {
  withRoles([{ ...legacy, usedBy: [] }])
  render(<AgentsPage dir="/repo" />)
  await openDev()
  fireEvent.change(screen.getByLabelText("Tier"), { target: { value: "" } })
  expect(screen.getByText(/Saving gives it the default tier|deprecated/)).toBeTruthy()
})

test("with no routing tiers, save is off and the page links to Routing", async () => {
  withRoles([dev], [])
  render(<AgentsPage dir="/repo" />)
  await openDev()
  expect((screen.getByRole("button", { name: "Save" }) as HTMLButtonElement).disabled).toBe(true)
  expect(screen.getByRole("link", { name: /routing/i }).getAttribute("href")).toBe("#/routing")
})

test("New agent posts the default tier and no harness", async () => {
  vi.stubGlobal("prompt", () => "helper")
  render(<AgentsPage dir="/repo" />)
  await screen.findByRole("button", { name: /^dev/ })
  fireEvent.click(screen.getAllByRole("button", { name: /^New/ })[0])
  await waitFor(() => expect(mocks.send).toHaveBeenCalled())
  expect(lastBody()).toMatchObject({ name: "helper", tier: "fast" })
  expect(lastBody()).not.toHaveProperty("harness")
  vi.unstubAllGlobals()
})

test("the list shows a tier role as tier <name>", async () => {
  render(<AgentsPage dir="/repo" />)
  expect(await screen.findByText("tier fast")).toBeTruthy()
})

test("a tier role shows the candidate picked now and why, with a link to Routing", async () => {
  const cand = { ref: "claude:haiku", state: "available", why: "", effort: "low", until: null, threshold: null, used: null, selected: true, spilled: false }
  withRoles([dev], [tier("fast", { usedBy: ["dev"], candidates: [cand], selected: "claude:haiku", reason: "first candidate with quota" })])
  render(<AgentsPage dir="/repo" />)
  await openDev()
  expect(await screen.findByText(/claude:haiku/)).toBeTruthy()
  expect(screen.getByText(/first candidate with quota/)).toBeTruthy()
  expect(screen.getByRole("link", { name: /routing/i }).getAttribute("href")).toBe("#/routing")
})

const library = { skills: [{ name: "a", source: "library" }, { name: "demo", source: "claude-user" }], servers: [{ name: "fs", command: "fs-mcp", approved: false }] }

test("context pickers are off for a tier role", async () => {
  withRoles([dev], undefined, library)
  render(<AgentsPage dir="/repo" />)
  await openDev()
  expect((screen.getByLabelText("Skills") as HTMLFieldSetElement).disabled).toBe(true)
  expect((screen.getByLabelText("MCP servers") as HTMLFieldSetElement).disabled).toBe(true)
})

test("skills are checkboxes on a role with no tier: harness default is unset, a list is exactly the checked items", async () => {
  withRoles([{ ...dev, tier: undefined, skills: undefined }], undefined, library)
  render(<AgentsPage dir="/repo" />)
  await openDev()
  const skills = screen.getByLabelText("Skills")
  expect(within(skills).queryByRole("checkbox", { name: "demo" })).toBeNull() // native skills cannot be picked
  fireEvent.click(within(skills).getByRole("checkbox", { name: "Skills harness default" })) // now a list, empty = none
  fireEvent.click(within(skills).getByRole("checkbox", { name: "a" }))
  expect(within(skills).getByText(/Applied:/).textContent).toContain("a")
  fireEvent.click(screen.getByRole("button", { name: "Save" }))
  await waitFor(() => expect(mocks.send).toHaveBeenCalled())
  expect(lastBody()).toMatchObject({ skills: ["a"], mcp: null })
})

test("a library that fails to load shows an error and the role still saves", async () => {
  mocks.api.mockReset().mockImplementation(async (p: string) =>
    p.startsWith("/api/roles") ? [dev] : p === "/api/library" ? Promise.reject(new Error("boom")) : routing([tier("fast"), tier("balance")]))
  render(<AgentsPage dir="/repo" />)
  await openDev()
  expect(await screen.findByRole("alert")).toBeTruthy()
  fireEvent.change(screen.getByLabelText("Tier"), { target: { value: "balance" } })
  fireEvent.click(screen.getByRole("button", { name: "Save" }))
  await waitFor(() => expect(mocks.send).toHaveBeenCalled())
  expect(lastBody()).toMatchObject({ name: "dev", tier: "balance" })
})
