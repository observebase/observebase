import { useCallback, useState, type ReactNode } from "react"

import { SidePanel } from "@/shell/side-panel"
import { useFoldSidebar } from "@/shell/use-fold-sidebar"

import { useHoldTrace, useReportTraceBeside } from "./trace-holder"
import { useRunBody } from "./use-run-body"

export type TracePlacement = { beside: boolean; foldsSidebar: boolean }

export function TracePanel({
  runId,
  beside,
  onClose,
  unread,
}: {
  runId: string
  beside: boolean
  onClose: () => void
  unread?: ReactNode
}) {
  const { description, body } = useRunBody(runId, unread)
  useReportTraceBeside(beside)
  return (
    <SidePanel
      title="Run"
      kind="run"
      panelKey="run"
      stacked={beside ? "beside" : "screen"}
      description={description}
      onClose={onClose}
    >
      {body}
    </SidePanel>
  )
}

export function useTracePanel(
  place: TracePlacement,
  owner: string,
  { foldsSidebar = false, hidden = false } = {}
): { openTrace: (runId: string) => void; tracePanel: ReactNode } {
  const [opened, setOpened] = useState<{ owner: string; runId: string }>()
  const { held, hold } = useHoldTrace()
  const runId = held && opened?.owner === owner ? opened.runId : null
  const shown = runId !== null && !hidden
  const openTrace = useCallback(
    (id: string) => {
      hold()
      setOpened({ owner, runId: id })
    },
    [owner, hold]
  )
  useFoldSidebar(
    !hidden && (foldsSidebar || (shown && place.beside && place.foldsSidebar))
  )
  return {
    openTrace,
    tracePanel: shown ? (
      <TracePanel
        key={runId}
        runId={runId}
        beside={place.beside}
        onClose={() => setOpened(undefined)}
      />
    ) : null,
  }
}
