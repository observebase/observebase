import type { ReactNode } from "react"

import { SidePanel } from "@/shell/side-panel"

import type { TracePlacement } from "../thread/thread-placement"
import { useReportTrace } from "./trace-holder"
import { goToTraceLine, traceLineOf } from "./trace-line"

export function TraceFrame({
  id,
  title = "Run",
  from,
  threadId = null,
  place,
  stacked = place.beside ? "beside" : "screen",
  description,
  controls,
  onClose,
  children,
}: {
  id: string
  title?: string
  from: string
  threadId?: string | null
  place: TracePlacement
  stacked?: "beside" | "screen" | "container"
  description?: string | undefined
  controls?: ReactNode
  onClose: () => void
  children: ReactNode
}) {
  useReportTrace(id, threadId, place)
  const close = () => {
    onClose()
    if (place.insteadOfThread) goToTraceLine(id, threadId)
  }
  const goToSource = () => {
    const isCovered = traceLineOf(id, threadId)?.closest("[hidden]") != null
    if (stacked === "screen" || isCovered) onClose()
    goToTraceLine(id, threadId)
  }
  return (
    <SidePanel
      title={title}
      source={{ name: from, onOpen: goToSource }}
      kind="run"
      panelKey="run"
      stacked={stacked}
      description={description}
      controls={controls}
      onClose={close}
    >
      {children}
    </SidePanel>
  )
}
