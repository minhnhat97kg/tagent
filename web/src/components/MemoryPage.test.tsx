import { afterEach, beforeEach, expect, test, vi } from "vitest"
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react"
import { api } from "@/api"
import { MemoryPage } from "./MemoryPage"

vi.mock("@/api", () => ({ api: vi.fn(), post: vi.fn(), send: vi.fn(), act: (p: Promise<unknown>) => p }))

const node = (id: string, label: string, extra: Record<string, unknown> = {}) => ({ scope: "repo", node: { id, label, kind: "text", content: "", tags: [], ...extra } })
const data = (nodes: unknown[], links: unknown[] = []) => ({ nodes, links })

beforeEach(() => {
  vi.mocked(api).mockReset()
  vi.spyOn(window, "confirm").mockReturnValue(true)
})
afterEach(() => { cleanup(); vi.restoreAllMocks() })

test("an empty scope shows a friendly guide to add nodes", async () => {
  vi.mocked(api).mockResolvedValue(data([]))
  render(<MemoryPage dir="/repo" />)
  expect(await screen.findByText(/No memory nodes in this scope yet/)).toBeTruthy()
  expect(screen.getByText("tagent memory add-node")).toBeTruthy()
})

test("a load failure is reported, not hidden", async () => {
  vi.mocked(api).mockRejectedValue(new Error("boom"))
  render(<MemoryPage dir="/repo" />)
  expect(await screen.findByRole("alert")).toBeTruthy()
  expect(screen.getByRole("alert").textContent).toContain("boom")
})

test("search and tag filters narrow the list", async () => {
  vi.mocked(api).mockResolvedValue(data([
    node("a", "Alpha", { tags: ["design"] }),
    node("b", "Beta", { tags: ["ops"] }),
  ]))
  render(<MemoryPage dir="/repo" />)
  await screen.findByRole("button", { name: "Alpha" })
  fireEvent.click(screen.getByRole("button", { name: "#ops" }))
  expect(screen.queryByRole("button", { name: "Alpha" })).toBeNull()
  fireEvent.click(screen.getByRole("button", { name: "#ops" }))
  fireEvent.change(screen.getByLabelText("Search memory"), { target: { value: "zzz" } })
  expect(screen.getByText("No nodes match.")).toBeTruthy()
})

test("a broken file node is marked in the list and on its page", async () => {
  vi.mocked(api).mockResolvedValue(data([node("f", "Notes", { kind: "file", ref: "gone.md" })].map(h => ({ ...h, broken_ref: true }))))
  render(<MemoryPage dir="/repo" />)
  fireEvent.click(await screen.findByRole("button", { name: /Notes/ }))
  expect(await screen.findByText(/Broken file reference/)).toBeTruthy()
})

test("content is shown as text: raw HTML and script are not rendered", async () => {
  const hostile = "<script>window.__pwned = true</script>\n\n**bold** <img src=x onerror=\"window.__pwned = true\">"
  vi.mocked(api).mockResolvedValue(data([node("t", "Doc", { content: hostile })]))
  render(<MemoryPage dir="/repo" />)
  fireEvent.click(await screen.findByRole("button", { name: "Doc" }))
  fireEvent.click(screen.getByRole("button", { name: "Preview" }))
  await waitFor(() => expect(document.querySelector("script")).toBeNull())
  expect(document.querySelector("img[onerror]")).toBeNull()
  expect((window as unknown as { __pwned?: boolean }).__pwned).toBeUndefined()
  expect(document.querySelector("strong")?.textContent).toBe("bold")
})

test("a failed save is reported and the draft is kept", async () => {
  vi.mocked(api).mockResolvedValueOnce(data([])).mockRejectedValueOnce(new Error("disk full"))
  render(<MemoryPage dir="/repo" />)
  fireEvent.click(await screen.findByRole("button", { name: "New" }))
  fireEvent.change(screen.getByLabelText("Title"), { target: { value: "Idea" } })
  fireEvent.click(screen.getByRole("button", { name: "Save" }))
  expect(await screen.findByText("Not saved: disk full")).toBeTruthy()
  expect((screen.getByLabelText("Title") as HTMLInputElement).value).toBe("Idea")
})

test("deleting a node asks first and removes it only when confirmed", async () => {
  vi.mocked(api).mockResolvedValueOnce(data([node("a", "Alpha")])).mockResolvedValueOnce(undefined).mockResolvedValueOnce(data([]))
  vi.mocked(window.confirm).mockReturnValueOnce(false)
  render(<MemoryPage dir="/repo" />)
  fireEvent.click(await screen.findByRole("button", { name: "Alpha" }))
  fireEvent.click(screen.getByRole("button", { name: "Delete node" }))
  expect(window.confirm).toHaveBeenCalledWith("Delete this node?")
  expect(vi.mocked(api).mock.calls.some(c => String(c[1]?.method) === "DELETE")).toBe(false)
  fireEvent.click(screen.getByRole("button", { name: "Delete node" }))
  await waitFor(() => expect(vi.mocked(api).mock.calls.some(c => String(c[1]?.method) === "DELETE")).toBe(true))
})

test("backlinks and links navigate to the other node", async () => {
  vi.mocked(api).mockResolvedValue(data(
    [node("a", "Alpha"), node("b", "Beta")],
    [{ id: "l1", from: "a", to: "b", label: "depends on" }],
  ))
  render(<MemoryPage dir="/repo" />)
  fireEvent.click(await screen.findByRole("button", { name: "Alpha" }))
  fireEvent.click(within(screen.getByLabelText("Links")).getByRole("button", { name: "Beta" }))
  expect((screen.getByLabelText("Title") as HTMLInputElement).value).toBe("Beta")
  expect(within(screen.getByLabelText("Links")).getByRole("button", { name: "Alpha" })).toBeTruthy() // the backlink from Alpha
})

test("typing [[ offers nodes to link", async () => {
  vi.mocked(api).mockResolvedValue(data([node("a", "Alpha"), node("b", "Beta")]))
  render(<MemoryPage dir="/repo" />)
  fireEvent.click(await screen.findByRole("button", { name: "Alpha" }))
  const body = screen.getByLabelText("Content") as HTMLTextAreaElement
  fireEvent.change(body, { target: { value: "see [[Be", selectionStart: 8 } })
  fireEvent.click(await screen.findByRole("option", { name: "Beta" }))
  expect(body.value).toBe("see [[Beta]]")
})

test("the graph view shows an empty state when there are no nodes", async () => {
  vi.mocked(api).mockResolvedValue(data([]))
  render(<MemoryPage dir="/repo" />)
  await screen.findByText(/No memory nodes in this scope yet/)
  fireEvent.click(screen.getByRole("tab", { name: /Graph/ }))
  expect(await screen.findByText(/The graph is empty/)).toBeTruthy()
})

test("the graph draws nodes and labelled links", async () => {
  vi.mocked(api).mockResolvedValue(data(
    [node("a", "Alpha"), node("b", "Beta")],
    [{ id: "l1", from: "a", to: "b", label: "depends on" }],
  ))
  render(<MemoryPage dir="/repo" />)
  await screen.findByRole("button", { name: "Alpha" })
  fireEvent.click(screen.getByRole("tab", { name: /Graph/ }))
  const canvas = await screen.findByRole("region", { name: "Flow canvas" })
  expect(within(canvas).getByText("Alpha")).toBeTruthy()
  expect(within(canvas).getByText("Beta")).toBeTruthy()
  expect(within(canvas).getByText("depends on")).toBeTruthy()
})

test("the graph marks a broken file node", async () => {
  vi.mocked(api).mockResolvedValue(data([{ ...node("f", "Notes", { kind: "file", ref: "gone.md" }), broken_ref: true }]))
  render(<MemoryPage dir="/repo" />)
  await screen.findByRole("button", { name: /Notes/ })
  fireEvent.click(screen.getByRole("tab", { name: /Graph/ }))
  expect(within(await screen.findByRole("region", { name: "Flow canvas" })).getByText("Broken file")).toBeTruthy()
})

test("the graph follows search and tag filters, and says when nothing matches", async () => {
  vi.mocked(api).mockResolvedValue(data(
    [node("a", "Alpha", { tags: ["design"] }), node("b", "Beta", { tags: ["ops"] })],
    [{ id: "l1", from: "a", to: "b", label: "depends on" }],
  ))
  render(<MemoryPage dir="/repo" />)
  await screen.findByRole("button", { name: "Alpha" })
  fireEvent.click(screen.getByRole("tab", { name: /Graph/ }))
  fireEvent.click(await screen.findByRole("button", { name: "#ops" }))
  const canvas = screen.getByRole("region", { name: "Flow canvas" })
  expect(within(canvas).queryByText("Alpha")).toBeNull()
  expect(within(canvas).queryByText("depends on")).toBeNull()
  fireEvent.click(screen.getByRole("button", { name: "#ops" }))
  fireEvent.change(screen.getByLabelText("Search memory"), { target: { value: "zzz" } })
  expect(screen.getByText("No nodes match.")).toBeTruthy()
  expect(screen.queryByText(/The graph is empty/)).toBeNull()
})

test("the graph view reports a load failure instead of an empty graph", async () => {
  vi.mocked(api).mockRejectedValue(new Error("boom"))
  render(<MemoryPage dir="/repo" />)
  fireEvent.click(screen.getByRole("tab", { name: /Graph/ }))
  expect((await screen.findByRole("alert")).textContent).toContain("boom")
  expect(screen.queryByText(/The graph is empty/)).toBeNull()
})

test("switching to Shared reloads the graph with shared nodes and clears the selection", async () => {
  vi.mocked(api).mockImplementation(async (url: string) => url.includes("scope=shared")
    ? data([{ scope: "shared", node: { id: "s", label: "Shared idea", kind: "text", content: "", tags: [] } }])
    : data([node("a", "Repo note")]))
  render(<MemoryPage dir="/repo" />)
  fireEvent.click(await screen.findByRole("button", { name: "Repo note" }))
  fireEvent.change(screen.getByRole("combobox", { name: "Scope" }), { target: { value: "shared" } })
  await waitFor(() => expect(vi.mocked(api).mock.calls.some(c => String(c[0]).includes("scope=shared"))).toBe(true))
  expect((screen.getByLabelText("Title") as HTMLInputElement).value).toBe("") // the old node is no longer open
  fireEvent.click(screen.getByRole("tab", { name: /Graph/ }))
  const canvas = await screen.findByRole("region", { name: "Flow canvas" })
  expect(within(canvas).getByText("Shared idea")).toBeTruthy()
  expect(within(canvas).queryByText("Repo note")).toBeNull()
})

test("remounting the page returns to the Page view with filters cleared", async () => {
  vi.mocked(api).mockResolvedValue(data([node("a", "Alpha", { tags: ["ops"] })]))
  const first = render(<MemoryPage dir="/repo" />)
  await screen.findByRole("button", { name: "Alpha" })
  fireEvent.click(screen.getByRole("tab", { name: /Graph/ }))
  fireEvent.change(screen.getByLabelText("Search memory"), { target: { value: "zzz" } })
  first.unmount()
  render(<MemoryPage dir="/repo" />)
  expect(screen.getByRole("tab", { name: /Page/ }).getAttribute("aria-selected")).toBe("true")
  await screen.findByRole("button", { name: "Alpha" })
  expect((screen.getByLabelText("Search memory") as HTMLInputElement).value).toBe("")
})

test("a url node is saved with its address as content, which the backend validates", async () => {
  vi.mocked(api).mockResolvedValue(data([]))
  render(<MemoryPage dir="/repo" />)
  fireEvent.click(await screen.findByRole("button", { name: /New/ }))
  fireEvent.change(screen.getByLabelText("Title"), { target: { value: "Docs" } })
  fireEvent.change(screen.getByLabelText("Kind"), { target: { value: "url" } })
  fireEvent.change(screen.getByLabelText("Reference"), { target: { value: "https://example.com" } })
  fireEvent.click(screen.getByRole("button", { name: "Save" }))
  const posted = () => vi.mocked(api).mock.calls.find(([, init]) => init?.method === "POST")
  await waitFor(() => expect(posted()).toBeTruthy())
  expect(JSON.parse(posted()![1]!.body as string).node).toMatchObject({ kind: "url", content: "https://example.com", ref: "" })
})

test("opening a truncated node loads its full content, so saving cannot cut the stored text", async () => {
  vi.mocked(api).mockImplementation((async (path: string) => path.includes("&id=")
    ? { scope: "repo", node: { id: "t", label: "Doc", kind: "text", content: "FULL TEXT", tags: [], rev: 1 } }
    : data([{ ...node("t", "Doc", { content: "FUL", rev: 1 }), truncated: true }])) as never)
  render(<MemoryPage dir="/repo" />)
  fireEvent.click(await screen.findByRole("button", { name: "Doc" }))
  await waitFor(() => expect((screen.getByLabelText("Content") as HTMLTextAreaElement).value).toBe("FULL TEXT"))
})
