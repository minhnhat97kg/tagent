import { afterEach, beforeEach, expect, test, vi } from "vitest"
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { AgentChat, cleanAnswer as cleanAnswerOf } from "./AgentChat"
import type { Feed } from "@/lib/transcript"
import type { Project } from "@/types"

const mocks = vi.hoisted(() => ({ api: vi.fn(), post: vi.fn() }))
vi.mock("@/api", () => ({ api: mocks.api, post: mocks.post }))
vi.mock("@/state", () => ({ useAppState: () => ({ state: { models: { claude: ["opus", "sonnet", "haiku"] } } }) }))

function feed(over: Partial<Feed> = {}): Feed {
  return { harness: "claude", status: "idle", items: [], cursor: "", reset: false, more: false, queued: [], ...over }
}

beforeEach(() => {
  mocks.api.mockReset().mockResolvedValue(feed({
    status: "running",
    items: [
      { id: "u.0", role: "user", text: "fix the board" },
      { id: "a.0", role: "tool", tool: { name: "Edit", label: "Edit Board.tsx", callId: "t1", input: "{}" } },
      { id: "r.0", role: "tool", tool: { callId: "t1", output: "edited" } },
      { id: "a.1", role: "assistant", text: "Done." },
    ],
    cursor: "a.1",
  }))
  mocks.post.mockReset().mockResolvedValue({ queued: false })
  Element.prototype.scrollTo = vi.fn()
})
afterEach(() => { cleanup(); vi.useRealTimers() })

test("a running agent is polled once a second, from a single chain", async () => {
  vi.useFakeTimers()
  mount()
  await vi.advanceTimersByTimeAsync(0)
  expect(mocks.api).toHaveBeenCalledTimes(1)
  await vi.advanceTimersByTimeAsync(999)
  expect(mocks.api).toHaveBeenCalledTimes(1)
  await vi.advanceTimersByTimeAsync(1)
  expect(mocks.api).toHaveBeenCalledTimes(2)
})

test("a kick during an in-flight poll does not start a second chain", async () => {
  vi.useFakeTimers()
  let release = (_f: Feed) => {}
  mocks.api.mockReset().mockImplementationOnce(() => new Promise<Feed>(r => { release = r }))
  mocks.api.mockResolvedValue(feed({ status: "idle" }))
  mocks.post.mockResolvedValue({ queued: true })
  const input = mount()
  await vi.advanceTimersByTimeAsync(0)
  fireEvent.change(input, { target: { value: "later" } })
  fireEvent.keyDown(input, { key: "Enter" })
  await vi.advanceTimersByTimeAsync(5000)
  expect(mocks.api).toHaveBeenCalledTimes(1)
  release(feed({ status: "idle" }))
  await vi.advanceTimersByTimeAsync(0)
  await vi.advanceTimersByTimeAsync(399)
  expect(mocks.api).toHaveBeenCalledTimes(1)
  await vi.advanceTimersByTimeAsync(1)
  expect(mocks.api).toHaveBeenCalledTimes(2)
})

test("a background agent is polled once a second too", async () => {
  vi.useFakeTimers()
  mocks.api.mockReset().mockResolvedValue(feed({ status: "background" }))
  mount()
  await vi.advanceTimersByTimeAsync(0)
  await vi.advanceTimersByTimeAsync(999)
  expect(mocks.api).toHaveBeenCalledTimes(1)
  await vi.advanceTimersByTimeAsync(1)
  expect(mocks.api).toHaveBeenCalledTimes(2)
})

test("a queued message that drains is not left as a stale chip when the status is unchanged", async () => {
  mocks.api.mockReset().mockResolvedValue(feed({ status: "running", queued: [] }))
  mocks.post.mockResolvedValue({ queued: true })
  const input = mount()
  await screen.findByRole("log")
  await userEvent.type(input, "after this{Enter}")
  expect(await screen.findByText("1 queued")).toBeTruthy()
  await waitFor(() => expect(screen.queryByText("1 queued")).toBeNull(), { timeout: 3000 })
})

function mount(onOpenTerminal = vi.fn(), onUnavailable = vi.fn(), project?: Project) {
  render(<AgentChat pane="%1" project={project} onOpenTerminal={onOpenTerminal} onUnavailable={onUnavailable} />)
  return screen.getByRole("textbox", { name: "Message agent" }) as HTMLTextAreaElement
}

test("renders messages and merges a tool result into its card", async () => {
  mount()
  expect(await screen.findByText("Done.")).toBeTruthy()
  expect(screen.getByText("fix the board")).toBeTruthy()
  expect(screen.getByText("Edit Board.tsx")).toBeTruthy()
  expect(screen.getByText("edited")).toBeTruthy()
  expect(screen.getByRole("status").textContent).toContain("Working")
  expect(mocks.api).toHaveBeenCalledWith("/api/agents/%251/transcript")
})

test("follows the cursor, and waits between polls", async () => {
  mount()
  await screen.findByText("Done.")
  await waitFor(() => expect(mocks.api.mock.calls.length).toBeGreaterThan(1), { timeout: 3000 })
  expect(mocks.api.mock.calls[1][0]).toBe("/api/agents/%251/transcript?after=a.1")
})

test("Enter sends, Shift+Enter keeps a newline, and IME composition does not send", async () => {
  const input = mount()
  await screen.findByText("Done.")
  await userEvent.type(input, "first{Shift>}{Enter}{/Shift}second")
  expect(input.value).toBe("first\nsecond")
  expect(mocks.post).not.toHaveBeenCalled()
  fireEvent.keyDown(input, { key: "Enter", isComposing: true })
  expect(mocks.post).not.toHaveBeenCalled()
  await userEvent.keyboard("{Enter}")
  expect(mocks.post).toHaveBeenCalledWith("/api/pane/send", { pane: "%1", data: "first\nsecond" })
  await waitFor(() => expect(input.value).toBe(""))
})

test("touch devices send on Enter too", async () => {
  vi.stubGlobal("matchMedia", () => ({ matches: true }))
  const input = mount()
  await screen.findByText("Done.")
  await userEvent.type(input, "hello{Enter}")
  expect(mocks.post).toHaveBeenCalledWith("/api/pane/send", { pane: "%1", data: "hello" })
  vi.unstubAllGlobals()
})

test("a busy agent queues the message and the queue is shown", async () => {
  mocks.post.mockResolvedValue({ queued: true })
  const input = mount()
  await screen.findByText("Done.")
  await userEvent.type(input, "after this{Enter}")
  expect(await screen.findByText("Queued until the agent is idle (1):")).toBeTruthy()
  expect(screen.getByText("after this")).toBeTruthy()
})

test("an approval shows the excerpt and only opens Terminal, never answers", async () => {
  mocks.api.mockResolvedValue(feed({ status: "waiting", screen: "Allow Bash?\n1. Yes\n2. No", items: [] }))
  const onOpenTerminal = vi.fn()
  mount(onOpenTerminal)
  expect(await screen.findByText(/Allow Bash\?/)).toBeTruthy()
  expect(screen.queryByRole("button", { name: /yes|no/i })).toBeNull()
  await userEvent.click(screen.getByRole("button", { name: "Open in Terminal" }))
  expect(onOpenTerminal).toHaveBeenCalled()
  expect(mocks.post).not.toHaveBeenCalled()
})

test("an unsupported or unreadable transcript tells the parent", async () => {
  mocks.api.mockResolvedValue(feed({ unsupported: true }))
  const onUnavailable = vi.fn()
  mount(undefined, onUnavailable)
  await waitFor(() => expect(onUnavailable).toHaveBeenCalled())
  expect(await screen.findByText(/not available for this agent/)).toBeTruthy()
})

test("shows an AskUserQuestion with its options and answers by the option number", async () => {
  const input = JSON.stringify({ questions: [{ question: "Which chat?", options: [{ label: "Both" }, { label: "Agent", description: "AgentChat" }] }] })
  mocks.api.mockReset().mockResolvedValue(feed({ status: "waiting", screen: "raw screen", items: [
    { id: "q.0", role: "tool", tool: { name: "AskUserQuestion", label: "AskUserQuestion", callId: "q1", input } },
  ] }))
  mount()
  expect(await screen.findByText("Which chat?")).toBeTruthy()
  expect(screen.queryByText("raw screen")).toBeNull()
  await userEvent.click(screen.getByRole("button", { name: /2\s*Agent/ }))
  expect(mocks.post).toHaveBeenCalledWith("/api/pane/input", { pane: "%1", data: "2" })
})

test("a pending question read off the screen is a card whose option is clickable", async () => {
  mocks.api.mockReset().mockResolvedValue(feed({ status: "waiting", items: [], ask: { header: "Pick", question: "Pick again", other: true, options: [{ n: 1, label: "Red", description: "Choose Red" }, { n: 2, label: "Green" }] } }))
  mount()
  expect(await screen.findByText("Pick again")).toBeTruthy()
  expect(screen.queryByText(/Approval needed/)).toBeNull()
  await userEvent.click(screen.getByRole("button", { name: /2\s*Green/ }))
  expect(mocks.post).toHaveBeenCalledWith("/api/pane/input", { pane: "%1", data: "2" })
  expect(screen.getByRole("button", { name: /Answer another way in Terminal/ })).toBeTruthy()
})

test("multi-select ticks by number, a typed answer picks the Type something row, review submits", async () => {
  mocks.api.mockReset().mockResolvedValue(feed({ status: "waiting", items: [], ask: { question: "Pick toppings", multi: true, otherN: 3, options: [{ n: 1, label: "Cheese", checked: true }, { n: 2, label: "Ham" }] } }))
  mount()
  expect((await screen.findByRole("checkbox", { name: /Cheese/ })).getAttribute("aria-checked")).toBe("true")
  expect(screen.getByRole("checkbox", { name: /Ham/ }).getAttribute("aria-checked")).toBe("false")
  await userEvent.click(screen.getByRole("checkbox", { name: /Ham/ }))
  expect(mocks.post).toHaveBeenCalledWith("/api/pane/input", { pane: "%1", data: "2" })
  await userEvent.click(screen.getByRole("button", { name: /Review & submit/ }))
  expect(mocks.post).toHaveBeenCalledWith("/api/pane/input", { pane: "%1", data: "\u001b[C" })
  await userEvent.type(screen.getByLabelText("Type your own answer"), "Tuna")
  await userEvent.click(screen.getByRole("button", { name: "Send answer" }))
  await waitFor(() => expect(mocks.post).toHaveBeenCalledWith("/api/pane/input", { pane: "%1", data: "\r" }))
  const sent = mocks.post.mock.calls.map(c => (c[1] as { data: string }).data)
  expect(sent.slice(-3)).toEqual(["3", "Tuna", "\r"])
})

test("an answered question collapses to one line and expands on tap", async () => {
  const input = JSON.stringify({ questions: [{ question: "Which chat?", options: [{ label: "Both" }, { label: "Agent" }] }] })
  mocks.api.mockReset().mockResolvedValue(feed({ items: [
    { id: "q.0", role: "tool", tool: { name: "AskUserQuestion", label: "AskUserQuestion", callId: "q1", input } },
    { id: "q.1", role: "tool", tool: { callId: "q1", output: 'Your questions have been answered: "Which chat?"="Agent". You can now continue' } },
  ] }))
  mount()
  const row = await screen.findByRole("button", { name: /Question: Which chat\?/ })
  expect(row.textContent).toContain("Agent")
  expect(row.textContent).not.toContain("answered")
  expect(screen.queryByText("Both")).toBeNull()
  await userEvent.click(row)
  expect(screen.getByText("Both")).toBeTruthy()
  expect(cleanAnswerOf('The user answered: "A?"="x y", "B?"="z". Read the answers carefully')).toBe("x y · z")
})

test("offers the harness's slash commands and completes one", async () => {
  const input = mount()
  await screen.findByText("Done.")
  await userEvent.type(input, "/comp")
  expect(screen.getByRole("listbox", { name: "Commands" })).toBeTruthy()
  await userEvent.keyboard("{Enter}")
  expect(input.value).toBe("/compact")
  expect(mocks.post).not.toHaveBeenCalled()
})

test("shows the model and switches it with /model", async () => {
  mocks.api.mockReset().mockResolvedValue(feed({ items: [{ id: "a.0", role: "assistant", text: "Hi", model: "claude-opus-5-5" }] }))
  mount()
  await userEvent.click(await screen.findByRole("button", { name: "Model: claude-opus-5-5" }))
  await userEvent.click(await screen.findByRole("menuitem", { name: "haiku" }))
  expect(mocks.post).toHaveBeenCalledWith("/api/pane/send", { pane: "%1", data: "/model haiku" })
})

test("folds consecutive tool calls into one line and keeps the status in the bar", async () => {
  mocks.api.mockReset().mockResolvedValue(feed({ status: "running", queued: ["/model haiku"], items: [
    { id: "a.0", role: "tool", tool: { name: "Bash", label: "Bash ls", callId: "t1", input: "{}" } },
    { id: "r.0", role: "tool", tool: { callId: "t1", output: "ok" } },
    { id: "a.1", role: "tool", tool: { name: "Bash", label: "Bash pwd", callId: "t2", input: "{}" } },
    { id: "r.1", role: "tool", tool: { callId: "t2", output: "ok" } },
    { id: "a.2", role: "tool", tool: { name: "Read", label: "Read a.ts", callId: "t3", input: "{}" } },
    { id: "m.0", role: "assistant", text: "| a | b |\n|---|---|\n| 1 | 2 |" },
  ] }))
  mount()
  expect(await screen.findByText("Bash ×2 · Read")).toBeTruthy()
  expect(screen.getByText("1 queued")).toBeTruthy()
  expect((await screen.findAllByRole("table")).length).toBe(1)
})

test("attached files upload, show a thumbnail or a file card, and their paths are sent with the message", async () => {
  const dir = "/Users/x/.local/state/tagent/uploads/0123456789abcdef01234567"
  const stored: Record<string, object> = {
    "shot.png": { path: `${dir}/shot.png`, url: "/api/uploads/0123456789abcdef01234567/shot.png", name: "shot.png", size: 10, image: true },
    "report.pdf": { path: `${dir}/report.pdf`, url: "/api/uploads/0123456789abcdef01234567/report.pdf", name: "report.pdf", size: 2048, image: false },
  }
  mocks.api.mockReset().mockImplementation(async (p: string, init?: RequestInit) => p.startsWith("/api/uploads")
    ? stored[((init?.body as FormData).get("file") as File).name]
    : feed({ items: [{ id: "a.1", role: "assistant", text: "Done." }], cursor: "a.1" }))
  mocks.post.mockReset().mockResolvedValue({ queued: false })
  mount()
  await screen.findByText("Done.")
  await userEvent.upload(screen.getByLabelText("Attach files"), [new File(["x"], "shot.png", { type: "image/png" }), new File(["y"], "report.pdf", { type: "application/pdf" })])
  expect(await screen.findByAltText("Attached")).toBeTruthy()
  expect(await screen.findByText("report.pdf")).toBeTruthy()
  expect(screen.getByText("2.0 KB")).toBeTruthy()
  await userEvent.click(screen.getByRole("button", { name: "Send" }))
  await waitFor(() => expect(mocks.post).toHaveBeenCalled())
  expect((mocks.post.mock.calls.at(-1)![1] as { data: string }).data).toBe(`${dir}/shot.png\n${dir}/report.pdf`)
})

test("a sent message shows its uploaded files instead of their paths", async () => {
  const dir = "/Users/x/.local/state/tagent/uploads/0123456789abcdef01234567"
  mocks.api.mockReset().mockResolvedValue(feed({ items: [{ id: "u.0", role: "user", text: `look at these\n${dir}/shot.png\n${dir}/report.pdf` }], cursor: "u.0" }))
  mount()
  expect((await screen.findByAltText("shot.png")).getAttribute("src")).toBe("/api/uploads/0123456789abcdef01234567/shot.png")
  const card = screen.getByRole("link", { name: /report\.pdf/ })
  expect(card.getAttribute("download")).toBe("report.pdf")
  expect(screen.queryByText(/uploads\/0123/)).toBeNull()
  expect(screen.getByText("look at these")).toBeTruthy()
})

test("an agent message shows an uploaded image as a thumbnail", async () => {
  const dir = "/Users/x/.local/state/tagent/uploads/0123456789abcdef01234567"
  mocks.api.mockReset().mockResolvedValue(feed({ items: [{ id: "a.0", role: "assistant", text: `here it is\n${dir}/shot.png` }], cursor: "a.0" }))
  mount()
  expect((await screen.findByAltText("shot.png")).getAttribute("src")).toBe("/api/uploads/0123456789abcdef01234567/shot.png")
  expect(screen.queryByText(/uploads\/0123/)).toBeNull()
  expect(screen.getByText("here it is")).toBeTruthy()
})

test("@ tags a ticket or a workflow and # tags tickets only", async () => {
  const project = { tasks: [{ id: "25", title: "Agents management", text: "", status: "building" }], workflows: [{ name: "feature", description: "plan, build", jobs: [], error: "" }] } as unknown as Project
  const input = mount(vi.fn(), vi.fn(), project)
  await screen.findByText("Done.")
  await userEvent.type(input, "see @feat")
  expect(screen.getAllByRole("option")).toHaveLength(1)
  await userEvent.keyboard("{Enter}")
  expect(input.value).toBe('see workflow "feature" ')
  // The picker puts the caret back on the next frame; typing before it lands loses the query.
  await new Promise(r => requestAnimationFrame(r))
  await userEvent.type(input, "and #2")
  const option = screen.getByRole("option")
  expect(option.textContent).toContain("Agents management")
  await userEvent.click(option.querySelector("button")!)
  expect(input.value).toBe('see workflow "feature" and task #25 (Agents management) ')
  expect(mocks.post).not.toHaveBeenCalled()
})

test("Save to ticket is offered only when the parent asks for it and posts that message", async () => {
  mocks.api.mockReset().mockResolvedValue(feed({ items: [
    { id: "u.0", role: "user", text: "what did we decide?" },
    { id: "a.0", role: "assistant", text: "Keep the queue." },
  ], cursor: "a.0" }))
  const onSave = vi.fn()
  render(<AgentChat pane="%1" onOpenTerminal={vi.fn()} onUnavailable={vi.fn()} onSave={onSave} />)
  expect((await screen.findAllByRole("button", { name: "Save to ticket" })).length).toBe(2)
  await userEvent.click(screen.getAllByRole("button", { name: "Save to ticket" })[1]!)
  expect(onSave).toHaveBeenCalledWith("Keep the queue.")
  cleanup()
  // Without onSave (an ordinary agent's Chat view) there is no such button.
  mocks.api.mockReset().mockImplementation(async () => feed({ items: [{ id: "a.1", role: "assistant", text: "Done." }], cursor: "a.1" }))
  mount()
  await screen.findByText("Done.")
  expect(screen.queryByRole("button", { name: "Save to ticket" })).toBeNull()
})

test("an opened tool card stays open when a second tool call arrives", async () => {
  mocks.api.mockReset()
    .mockResolvedValueOnce(feed({ status: "running", items: [{ id: "a.0", role: "tool", tool: { name: "Bash", label: "Bash ls", callId: "t1", input: "{}" } }], cursor: "a.0" }))
    .mockResolvedValue(feed({ status: "running", items: [{ id: "a.1", role: "tool", tool: { name: "Read", label: "Read a.ts", callId: "t2", input: "{}" } }], cursor: "a.1" }))
  mount()
  const card = (await screen.findByText("Bash ls")).closest("details")!
  card.open = true
  await screen.findByText("Bash · Read", undefined, { timeout: 3000 })
  expect(screen.getByText("Bash · Read").closest("details")).toBe(card)
  expect(card.open).toBe(true)
})

test("the thread shows a working indicator only while the agent runs, and message times", async () => {
  const items = [{ id: "a.0", role: "assistant" as const, text: "Hi", time: "2026-11-25T10:00:00Z" }]
  mocks.api.mockReset().mockResolvedValue(feed({ status: "running", items, cursor: "a.0" }))
  mount()
  await screen.findByText("Hi")
  expect(screen.getAllByText("Working")).toHaveLength(2)
  expect(document.querySelector("time")?.getAttribute("datetime")).toBe("2026-11-25T10:00:00Z")
  cleanup()
  mocks.api.mockReset().mockResolvedValue(feed({ status: "idle", items, cursor: "a.0" }))
  mount()
  await screen.findByText("Hi")
  expect(screen.queryByText("Working")).toBeNull()
})

test("shows the last request's context and hides the chip without data", async () => {
  const title = `${(45400).toLocaleString()} of ${(200000).toLocaleString()} tokens (23%)`
  mocks.api.mockReset().mockResolvedValue(feed({ context: { used: 45400, window: 200000, percent: 23 } }))
  mount()
  const chip = await screen.findByTitle(title)
  expect(chip.textContent).toBe("45.4k/200k · 23%")
  cleanup()
  mocks.api.mockReset().mockResolvedValue(feed({ items: [{ id: "a.0", role: "assistant", text: "no usage" }] }))
  mount()
  await screen.findByText("no usage")
  expect(screen.queryByTitle(/tokens \(/)).toBeNull()
})

test("the context chip updates after a reply and caps its percent", async () => {
  const title = (used: number, pct: number) => `${used.toLocaleString()} of ${(200000).toLocaleString()} tokens (${pct}%)`
  mocks.api.mockReset()
    .mockResolvedValueOnce(feed({ status: "running", context: { used: 1000, window: 200000, percent: 1 } }))
    .mockResolvedValue(feed({ status: "running", context: { used: 400000, window: 200000, percent: 140 } }))
  mount()
  expect((await screen.findByTitle(title(1000, 1))).textContent).toBe("1k/200k · 1%")
  await waitFor(() => expect(screen.getByTitle(title(400000, 100)).textContent).toBe("400k/200k · 100%"), { timeout: 3000 })
})

test("puts the model control in the header slot when given one", async () => {
  mocks.api.mockReset().mockResolvedValue(feed({ items: [{ id: "a.0", role: "assistant", text: "Hi", model: "claude-opus-5-5" }] }))
  const slot = document.body.appendChild(document.createElement("div"))
  render(<AgentChat pane="%1" onOpenTerminal={vi.fn()} onUnavailable={vi.fn()} headerSlot={slot} />)
  const button = await screen.findByRole("button", { name: "Model: claude-opus-5-5" })
  expect(slot.contains(button)).toBe(true)
  expect(button.textContent).toBe("opus-5-5")
  slot.remove()
})
