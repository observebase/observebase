import { lazy, Suspense, useCallback, useState, type ReactNode } from "react"
import { useLocation } from "@tanstack/react-router"

import { openPanelMins, useRoomClaims } from "@/components/dock/panel-room"

import { useHoldTrace } from "./trace-holder"
import { OpenTraceContext, type TracedAnswer } from "./trace-context"

const AnswerTracePanel = lazy(() =>
  import("./answer-trace-panel").then((module) => ({
    default: module.AnswerTracePanel,
  }))
)

type Opened = TracedAnswer & {
  path: string
  otherPanels: readonly number[]
  besideThread: boolean
}

const traceAndThread = new Set(["run", "thread"])
const isThread = ({ kind }: { kind?: string }) => kind === "thread"

export function TraceHost({ children }: { children: ReactNode }) {
  const path = useLocation({ select: (location) => location.pathname })
  const [opened, setOpened] = useState<Opened | null>(null)
  const { held, hold } = useHoldTrace()
  const claims = useRoomClaims()
  const threadShown = claims.some(isThread)
  if (opened !== null && opened.path !== path) setOpened(null)
  const shown = held && opened !== null && opened.path === path
  const open = useCallback(
    (traced: TracedAnswer) => {
      hold()
      setOpened({
        ...traced,
        path,
        otherPanels: openPanelMins(traceAndThread),
        besideThread: threadShown,
      })
    },
    [path, hold, threadShown]
  )
  return (
    <OpenTraceContext value={open}>
      {children}
      {shown ? (
        <Suspense fallback={null}>
          <AnswerTracePanel
            key={opened.runId ?? opened.answer.id}
            traced={opened}
            otherPanels={opened.otherPanels}
            besideThread={opened.besideThread || threadShown}
            onClose={() => setOpened(null)}
          />
        </Suspense>
      ) : null}
    </OpenTraceContext>
  )
}
