import type { ReactNode } from "react"

import { SidePanel } from "@/shell/side-panel"

import type { TracePlacement } from "../thread/thread-placement"
import { useReportTrace } from "./trace-holder"
import { goToTraceLine, traceLineOf } from "./trace-line"

export function TraceFrame({
  id,
  title = "Run",
  from,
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
  place: TracePlacement
  stacked?: "beside" | "screen" | "container"
  description?: string | undefined
  controls?: ReactNode
  onClose: () => void
  children: ReactNode
}) {
  useReportTrace(id, place)
  const close = () => {
    onClose()
    if (place.insteadOfThread) goToTraceLine(id)
  }
  const goToSource = () => {
    const isCovered = traceLineOf(id)?.closest("[hidden]") != null
    if (stacked === "screen" || isCovered) onClose()
    goToTraceLine(id)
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
