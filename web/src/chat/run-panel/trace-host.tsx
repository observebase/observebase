import { lazy, Suspense, useCallback, useState, type ReactNode } from "react"
import { useLocation } from "@tanstack/react-router"

import { openPanelMins, useRoomClaims } from "@/components/dock/panel-room"

import { useHoldTrace, useIsThreadBeside } from "./trace-holder"
import { OpenTraceContext, type TracedAnswer } from "./trace-context"

const AnswerTracePanel = lazy(() =>
  import("./answer-trace-panel").then((module) => ({
    default: module.AnswerTracePanel,
  }))
)

type Opened = TracedAnswer & {
  path: string
  otherPanels: readonly number[]
  threadId: string | null
}

const traceAndThread = new Set(["run", "thread"])
const isThread = ({ kind }: { kind?: string }) => kind === "thread"

export function TraceHost({ children }: { children: ReactNode }) {
  const path = useLocation({ select: (location) => location.pathname })
  const [opened, setOpened] = useState<Opened | null>(null)
  const { held, hold } = useHoldTrace()
  const claims = useRoomClaims()
  const threadBeside = useIsThreadBeside()
  if (opened !== null && opened.path !== path) setOpened(null)
  const shown = held && opened !== null && opened.path === path
  const open = useCallback(
    (traced: TracedAnswer, threadId: string | null) => {
      hold()
      setOpened({
        ...traced,
        path,
        otherPanels: openPanelMins(traceAndThread),
        threadId,
      })
    },
    [path, hold]
  )
  return (
    <OpenTraceContext value={open}>
      {children}
      {shown ? (
        <Suspense fallback={null}>
          <AnswerTracePanel
            key={opened.runId ?? opened.answer.id}
            traced={opened}
            threadId={opened.threadId}
            otherPanels={opened.otherPanels}
            besideThread={threadBeside || claims.some(isThread)}
            onClose={() => setOpened(null)}
          />
        </Suspense>
      ) : null}
    </OpenTraceContext>
  )
}
