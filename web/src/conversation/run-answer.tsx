import { useEffect, useRef, type ReactNode } from "react"
import { useQuery, useQueryClient } from "@tanstack/react-query"
import { Link } from "@tanstack/react-router"

import { threadKeys } from "@/api/keys"
import type { Message, Thread } from "@/comments/thread-queries"
import { observebaseRequestQuery } from "@/observebase/queries"
import { StopRequestButton } from "@/observebase/request-actions"
import { cn } from "@/lib/utils"
import { runLink } from "@/lib/links"

import { reviseBlock, threadPlace, type AgentGate } from "./delivery"
import { subjectOf } from "./send-plan"
import { ThreadAnswer } from "./thread-answer"
import { ThreadRunCard } from "./thread-run"
import {
  runLineText,
  runProgress,
  type Run,
  type RunProgress,
} from "./thread-state"
import { useReviseAnswer } from "./use-revise-answer"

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

const answeredReply = "Answered."

export function answerCoversBody(
  message: Message,
  answer: MessageAnswer | null
): boolean {
  return answer !== null && message.body === answeredReply
}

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
  target,
  thread,
  gate,
  builtinRunId,
  actions,
}: {
  answer: MessageAnswer
  target: string
  thread: Thread
  gate: AgentGate
  builtinRunId: string | null
  actions?: ReactNode
}) {
  const subject = subjectOf(target)
  const answerId = answer.finding.id
  const runId = answer.finding.agent_request_id
  const mayRevise =
    subject?.kind === "dashboard" && thread.allowed_actions.includes("reply")

  const { revise, pending } = useReviseAnswer({
    subject,
    place: threadPlace(thread.id, thread),
    revised: subject,
    answerId,
  })
  const run = useQuery({
    ...observebaseRequestQuery(builtinRunId ?? ""),
    enabled: builtinRunId !== null,
    retry: false,
  }).data

  if (runId === null) return null

  return (
    <ThreadAnswer
      finding={answer.finding}
      requestId={runId}
      run={run}
      summary={answer.run}
      openable={builtinRunId !== null}
      actions={actions}
      canSave={answer.can_save && subject?.kind !== "observation"}
      revise={
        mayRevise
          ? {
              onRevise: revise,
              pending,
              blocked: reviseBlock(gate, thread.agent?.kind === "builtin"),
              dashboardId: subject.id,
            }
          : undefined
      }
    />
  )
}
