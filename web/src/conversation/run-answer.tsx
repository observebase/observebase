import { useEffect, useRef } from "react"
import { useQuery, useQueryClient } from "@tanstack/react-query"
import { Link } from "@tanstack/react-router"

import { threadKeys } from "@/api/keys"
import { placeInSharedThread } from "@/chat/answer-place"
import { RecordedAnswer } from "@/chat/recorded-answer"
import type { Message, Thread } from "@/comments/thread-queries"
import { observebaseRequestQuery } from "@/observebase/queries"
import { StopRequestButton } from "@/observebase/request-actions"
import { cn } from "@/lib/utils"
import { runLink } from "@/lib/links"

import type { AgentGate } from "./delivery"
import { ThreadRunCard } from "./thread-run"
import {
  runLineText,
  runProgress,
  type Run,
  type RunProgress,
} from "./thread-state"

const runLinkClass = "underline underline-offset-2 hover:text-foreground"

export function RunLink({
  runId,
  className,
}: {
  runId: string
  className?: string
}) {
  return (
    <Link {...runLink(runId)} className={cn(runLinkClass, className)}>
      View the run
    </Link>
  )
}

export function useRefreshThreadsWhenEnded(progress: RunProgress) {
  const queryClient = useQueryClient()
  const phase =
    progress === "queued" || progress === "running" ? "working" : progress
  const last = useRef(phase)
  useEffect(() => {
    const unfinished =
      last.current === "working" || last.current === "input_required"
    if (unfinished && last.current !== phase) {
      void queryClient.invalidateQueries({ queryKey: threadKeys.all })
    }
    last.current = phase
  }, [phase, queryClient])
}

export function RunLine({
  run,
  agentName,
}: {
  run: Pick<Run, "id" | "status" | "assigned_kind">
  agentName: string
}) {
  const builtin = run.assigned_kind === "builtin"
  const request = useQuery({
    ...observebaseRequestQuery(run.id),
    enabled: builtin,
    retry: false,
  })
  const progress = runProgress(request.data, run.status)
  useRefreshThreadsWhenEnded(progress)
  const line = (
    <div className="flex items-center gap-2">
      <p role="status" className="text-xs text-muted-foreground">
        {runLineText(run, progress, agentName)}
        {builtin ? (
          <>
            {" · "}
            <RunLink runId={run.id} />
          </>
        ) : null}
      </p>
      {builtin ? <StopRequestButton requestId={run.id} variant="text" /> : null}
    </div>
  )
  const detail = request.data
  if (
    detail === undefined ||
    detail.usage?.stage === undefined ||
    (progress !== "queued" && progress !== "running")
  )
    return line
  return <ThreadRunCard run={detail} status={line} />
}

type MessageAnswer = NonNullable<Message["answer"]>

export function shownAnswer(
  message: Message,
  thread: Thread | undefined
): MessageAnswer | null {
  const answer = message.answer ?? null
  if (answer === null || thread === undefined) return null
  return answer.finding.agent_request_id === null ? null : answer
}

export function RunAnswer({
  answer,
  thread,
  gate,
  builtinRunId,
  from,
}: {
  answer: MessageAnswer
  thread: Thread
  gate: AgentGate
  builtinRunId: string | null
  from: string
}) {
  const run = useQuery({
    ...observebaseRequestQuery(builtinRunId ?? ""),
    enabled: builtinRunId !== null,
    retry: false,
  }).data
  return (
    <RecordedAnswer
      finding={answer.finding}
      from={from}
      request={run}
      runId={builtinRunId}
      summary={answer.run ?? null}
      at={{
        ...placeInSharedThread(thread),
        canSave: answer.can_save,
        gate,
      }}
    />
  )
}
