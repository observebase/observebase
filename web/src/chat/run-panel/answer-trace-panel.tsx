import { useCallback, useState } from "react"

import type { Answer } from "@/answers/queries"
import { SidePanel } from "@/shell/side-panel"
import { useFoldSidebar } from "@/shell/use-fold-sidebar"

import { useThreadPlacement } from "../thread/thread-placement"
import { FactList } from "./run-body"
import { RunEvidence } from "./run-evidence"
import { useRunTarget, type RunTarget } from "./run-target"
import { evidenceRows, factsOfAnswer } from "./run-trace-model"
import type { TracedAnswer } from "./trace-context"
import { useReportTraceBeside } from "./trace-holder"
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
  traced: { runId, answer, summary },
  otherPanels,
  onClose,
}: {
  traced: TracedAnswer
  otherPanels: readonly number[]
  onClose: () => void
}) {
  const { beside, foldsSidebar } = useThreadPlacement({
    otherPanels,
    inPlace: true,
  }).trace
  useFoldSidebar(beside && foldsSidebar)
  useReportTraceBeside(beside)
  const alone = (
    <AnswerBody id={runId ?? answer.id} answer={answer} summary={summary} />
  )
  if (runId !== null) {
    return (
      <TracePanel
        runId={runId}
        beside={beside}
        onClose={onClose}
        unread={alone}
      />
    )
  }
  return (
    <SidePanel
      title="Answer"
      kind="run"
      panelKey="run"
      stacked={beside ? "beside" : "screen"}
      onClose={onClose}
    >
      {alone}
    </SidePanel>
  )
}
