import { useCallback, useState, type ReactNode } from "react"

import { useFoldSidebar } from "@/shell/use-fold-sidebar"

import type { TracePlacement } from "../thread/thread-placement"
import { TraceFrame } from "./trace-frame"
import { useGivesWayToThread, useHoldTrace } from "./trace-holder"
import { useRunBody } from "./use-run-body"

export function TracePanel({
  runId,
  from,
  threadId = null,
  place,
  onClose,
  unread,
}: {
  runId: string
  from: string
  threadId?: string | null
  place: TracePlacement
  onClose: () => void
  unread?: ReactNode
}) {
  const { description, body } = useRunBody(runId, unread)
  return (
    <TraceFrame
      id={runId}
      from={from}
      threadId={threadId}
      place={place}
      description={description}
      onClose={onClose}
    >
      {body}
    </TraceFrame>
  )
}

export type TracedThread = { id: string; title: string }

export function useTracePanel(
  place: TracePlacement,
  owner: string,
  { foldsSidebar = false, hidden = false } = {}
): {
  openTrace: (runId: string, thread?: TracedThread) => void
  tracePanel: ReactNode
} {
  const [opened, setOpened] = useState<{
    owner: string
    runId: string
    thread: TracedThread | undefined
  }>()
  const { held, hold } = useHoldTrace()
  const givesWay = useGivesWayToThread(place)
  const shown =
    held && !hidden && !givesWay && opened?.owner === owner ? opened : undefined
  const openTrace = useCallback(
    (runId: string, thread?: TracedThread) => {
      hold()
      setOpened({ owner, runId, thread })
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
          from={shown.thread?.title ?? "from chat"}
          threadId={shown.thread?.id ?? null}
          place={place}
          onClose={() => setOpened(undefined)}
        />
      ),
  }
}
