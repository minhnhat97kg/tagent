import { useRef, useState } from "react"
import { ListTodo } from "lucide-react"
import { Board, TaskDrawer } from "@/components/Board"
import { Panel } from "@/components/Panel"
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
      ? <Panel className="min-h-0 min-w-0 flex-1" icon={<ListTodo className="text-amber-600" />} title="Tasks" bodyClass="flex flex-col overflow-hidden"><Board dir={dir} proj={proj} reload={reload} selectedID={openId} onSelect={open} /></Panel>
      : <TasksPanel proj={proj} dir={dir} reload={reload} className="min-h-0 flex-1" openId={openId} onOpen={open} />}
    <TaskDrawer proj={proj} dir={dir} reload={reload} id={openId} onClose={() => setOpenId(undefined)} onOpen={setOpenId} origin={origin} />
  </div>
}

// TasksColumn is the Tasks column on home: the pane's own Panel header carries the grip, close and maximize.
export function TasksColumn({ proj, dir, reload }: { proj?: Project; dir: string; reload: () => void }) {
  return <div className="group/pane flex min-h-0 min-w-0 flex-1 flex-col"><TasksPane proj={proj} dir={dir} reload={reload} /></div>
}
