import { useCallback, useState } from "react"

import type { Answer } from "@/answers/queries"
import { useFoldSidebar } from "@/shell/use-fold-sidebar"

import { useThreadPlacement } from "../thread/thread-placement"
import { FactList } from "./run-body"
import { RunEvidence } from "./run-evidence"
import { useRunTarget, type RunTarget } from "./run-target"
import { evidenceRows, factsOfAnswer } from "./run-trace-model"
import type { TracedAnswer } from "./trace-context"
import { TraceFrame } from "./trace-frame"
import { useGivesWayToThread } from "./trace-holder"
import { useDatasourceNames } from "./use-datasource-names"
import { TracePanel } from "./use-trace-panel"

function AnswerBody({
  id,
  answer,
  summary,
}: {
  id: string
  answer: Answer
  summary: TracedAnswer["summary"]
}) {
  const target = useRunTarget((state) =>
    state.target?.id === id ? state.target : null
  )
  const [reached, setReached] = useState<RunTarget | null>(null)
  const revealed = useCallback(() => setReached(target), [target])
  const evidenceId = target?.evidenceId ?? null
  return (
    <>
      <FactList
        label="Answer summary"
        facts={factsOfAnswer(answer, summary, useDatasourceNames())}
      />
      <h3 className="text-13 font-medium">Evidence</h3>
      <RunEvidence
        ownerId={id}
        finding={answer}
        rows={evidenceRows(answer, [])}
        highlighted={evidenceId}
        reveal={target === reached ? null : evidenceId}
        onRevealed={revealed}
      />
    </>
  )
}

export function AnswerTracePanel({
  traced: { runId, answer, summary, from },
  threadId,
  otherPanels,
  besideThread,
  onClose,
}: {
  traced: TracedAnswer
  threadId: string | null
  otherPanels: readonly number[]
  besideThread: boolean
  onClose: () => void
}) {
  const place = useThreadPlacement({
    otherPanels,
    besideThread,
    inPlace: true,
  }).trace
  const givesWay = useGivesWayToThread(place)
  useFoldSidebar(!givesWay && place.beside && place.foldsSidebar)
  if (givesWay) return null
  const alone = (
    <AnswerBody id={runId ?? answer.id} answer={answer} summary={summary} />
  )
  if (runId !== null) {
    return (
      <TracePanel
        runId={runId}
        from={from}
        threadId={threadId}
        place={place}
        onClose={onClose}
        unread={alone}
      />
    )
  }
  return (
    <TraceFrame
      id={answer.id}
      title="Answer"
      from={from}
      threadId={threadId}
      place={place}
      onClose={onClose}
    >
      {alone}
    </TraceFrame>
  )
}
