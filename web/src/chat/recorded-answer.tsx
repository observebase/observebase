import type { Answer } from "@/answers/queries"
import { runSummaryText } from "@/conversation/thread-answer-model"
import type { ObservebaseRequest } from "@/observebase/queries"

import { AnswerButtons } from "./answer-buttons"
import type { AnswerPlace } from "./answer-place"
import { AnswerText } from "./answer-text"
import { OpenLine, RunLine } from "./run-line"
import {
  useOpenAnswerTrace,
  type TracedAnswer,
} from "./run-panel/trace-context"

export function RecordedAnswer({
  finding,
  request,
  runId = request?.id ?? null,
  summary = null,
  at,
}: {
  finding: Answer
  request?: ObservebaseRequest | undefined
  runId?: string | null
  summary?: TracedAnswer["summary"]
  at: AnswerPlace
}) {
  const openTrace = useOpenAnswerTrace({ runId, answer: finding, summary })
  const opens = runId !== null || finding.evidence.length > 0
  const onOpen = opens ? () => openTrace(null) : undefined
  return (
    <div className="flex min-w-0 flex-col gap-2">
      <AnswerText finding={finding} onPick={openTrace} />
      <AnswerButtons finding={finding} request={request} at={at} />
      {request !== undefined ? (
        <RunLine kind={request.kind} request={request} onOpen={onOpen} />
      ) : summary !== null ? (
        <OpenLine text={runSummaryText(summary)} onOpen={onOpen} />
      ) : opens ? (
        <OpenLine
          text={runId === null ? "Evidence" : "Trace"}
          onOpen={onOpen}
        />
      ) : null}
    </div>
  )
}
