import { afterEach, expect, test, vi } from "vitest"
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react"
import { CustomPane } from "./CustomPane"

const mocks = vi.hoisted(() => ({ api: vi.fn() }))
vi.mock("@/api", () => ({ api: mocks.api, send: vi.fn(), act: (p: Promise<unknown>) => p }))
vi.mock("@/components/ExtPane", () => ({
  ExtPane: ({ name, voice }: { name: string; voice?: boolean }) => <b data-testid="ext" data-name={name} data-voice={String(!!voice)} />,
}))
afterEach(() => { cleanup(); vi.unstubAllGlobals(); mocks.api.mockReset() })

test("the header deletes a pane only after the user confirms, then reloads the list", async () => {
  mocks.api.mockResolvedValue({})
  const reload = vi.fn()
  vi.stubGlobal("confirm", vi.fn().mockReturnValueOnce(false).mockReturnValue(true))
  render(<CustomPane info={{ name: "office", agent: false, actions: false }} reload={reload} />)
  const button = screen.getByRole("button", { name: "Delete office" })
  fireEvent.click(button)
  expect(mocks.api).not.toHaveBeenCalled()
  fireEvent.click(button)
  expect(mocks.api).toHaveBeenCalledWith("/api/ext/office", { method: "DELETE" })
  await waitFor(() => expect(reload).toHaveBeenCalled())
})

test("the built-in assistant gets the mic; other and agent-made panes do not", () => {
  mocks.api.mockResolvedValue({})
  const reload = () => {}
  const { rerender } = render(<CustomPane info={{ name: "assistant", agent: false, actions: false }} reload={reload} />)
  expect(screen.getByTestId("ext").dataset.voice).toBe("true")
  rerender(<CustomPane info={{ name: "assistant", agent: true, actions: true }} reload={reload} />)
  expect(screen.getByTestId("ext").dataset.voice).toBe("false")
  rerender(<CustomPane info={{ name: "office", agent: false, actions: false }} reload={reload} />)
  expect(screen.getByTestId("ext").dataset.voice).toBe("false")
})
