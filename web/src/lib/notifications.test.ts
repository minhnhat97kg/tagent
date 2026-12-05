import { expect, test } from "vitest"
import { notifications } from "./notifications"
import type { Project, Task } from "@/types"

test("a blocked ticket notice carries its own board, so a reply lands there", () => {
  const task = { id: "7", title: "Pick a color", text: "Pick a color", status: "blocked", needs: [] } as unknown as Task
  const proj = { dir: "/p/other", tasks: [task], statuses: [], roles: ["implementer"], blockedReasons: { "7": "Which color?" } } as unknown as Project
  const [n] = notifications([], proj)
  expect(n).toMatchObject({ kind: "blocked", dir: "/p/other", reason: "Which color?" })
})
