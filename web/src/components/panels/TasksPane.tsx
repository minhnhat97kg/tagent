import { useRef, useState } from "react"
import { ListTodo } from "lucide-react"
import { Board, TaskDrawer } from "@/components/Board"
import { NoPaneChrome, PaneHeader } from "@/components/PaneChrome"
import { TasksPanel } from "@/components/panels/TasksPanel"
import { useSize } from "@/hooks/useSize"
import type { Project } from "@/types"

// From this width the Tasks pane is the board, whose lanes scroll sideways; narrower, it is the list.
const BOARD_MIN_WIDTH = 600

// TasksPane is the Tasks pane. It follows its own width, not the window's. The open ticket lives
// here and shows in the side drawer, so it stays open when the pane switches between list and board.
export function TasksPane({ proj, dir, reload }: { proj?: Project; dir: string; reload: () => void }) {
  const [ref, { w }] = useSize()
  const [openId, setOpenId] = useState<string>()
  const origin = useRef<HTMLElement | null>(null)
  const open = (id: string, from: HTMLElement) => { origin.current = from; setOpenId(id) }
  return <div ref={ref} className="tasks-pane flex min-h-0 flex-1 flex-col">
    {w >= BOARD_MIN_WIDTH
      ? <section className="flex min-h-0 min-w-0 flex-1 flex-col overflow-hidden rounded-lg border bg-card"><Board dir={dir} proj={proj} reload={reload} selectedID={openId} onSelect={open} /></section>
      : <TasksPanel proj={proj} dir={dir} reload={reload} className="min-h-0 flex-1" openId={openId} onOpen={open} />}
    <TaskDrawer proj={proj} dir={dir} reload={reload} id={openId} onClose={() => setOpenId(undefined)} onOpen={setOpenId} origin={origin} />
  </div>
}

// TasksColumn is the Tasks column on home. Workflows is a pane of its own (pane menu), not a tab here.
export function TasksColumn({ proj, dir, reload }: { proj?: Project; dir: string; reload: () => void }) {
  return <div className="group/pane flex min-h-0 min-w-0 flex-1 flex-col">
    <PaneHeader as="div" className="mb-1 h-8 shrink-0 px-1.5">
      <span className="flex h-7 items-center gap-1.5 px-2.5 text-[12.5px] font-semibold"><ListTodo className="size-4" />Tasks</span>
    </PaneHeader>
    <NoPaneChrome><TasksPane proj={proj} dir={dir} reload={reload} /></NoPaneChrome>
  </div>
}
