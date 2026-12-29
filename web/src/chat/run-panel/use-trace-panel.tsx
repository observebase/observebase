import { useCallback, useState, type ReactNode } from "react"

import { useFoldSidebar } from "@/shell/use-fold-sidebar"

import type { TracePlacement } from "../thread/thread-placement"
import { TraceFrame } from "./trace-frame"
import { useGivesWayToThread, useHoldTrace } from "./trace-holder"
import { useRunBody } from "./use-run-body"

export function TracePanel({
  runId,
  from,
  place,
  onClose,
  unread,
}: {
  runId: string
  from: string
  place: TracePlacement
  onClose: () => void
  unread?: ReactNode
}) {
  const { description, body } = useRunBody(runId, unread)
  return (
    <TraceFrame
      id={runId}
      from={from}
      place={place}
      description={description}
      onClose={onClose}
    >
      {body}
    </TraceFrame>
  )
}

export function useTracePanel(
  place: TracePlacement,
  owner: string,
  { foldsSidebar = false, hidden = false } = {}
): {
  openTrace: (runId: string, threadTitle?: string) => void
  tracePanel: ReactNode
} {
  const [opened, setOpened] = useState<{
    owner: string
    runId: string
    from: string
  }>()
  const { held, hold } = useHoldTrace()
  const givesWay = useGivesWayToThread(place)
  const shown =
    held && !hidden && !givesWay && opened?.owner === owner ? opened : undefined
  const openTrace = useCallback(
    (runId: string, threadTitle?: string) => {
      hold()
      setOpened({ owner, runId, from: threadTitle ?? "from chat" })
    },
    [owner, hold]
  )
  useFoldSidebar(
    !hidden &&
      (foldsSidebar ||
        (shown !== undefined && place.beside && place.foldsSidebar))
  )
  return {
    openTrace,
    tracePanel:
      shown === undefined ? null : (
        <TracePanel
          key={shown.runId}
          runId={shown.runId}
          from={shown.from}
          place={place}
          onClose={() => setOpened(undefined)}
        />
      ),
  }
}
