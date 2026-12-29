import type { ThreadLineState } from "@/chat/thread/thread-line-state"
import type { ThreadWithMessages } from "@/comments/thread-queries"
import { shownAnswer } from "@/conversation/run-answer"
import { askedAgentName, type Run } from "@/conversation/thread-state"

export type ThreadDigest = {
  title: string
  state: ThreadLineState
  runId: string | null
}

function askedState(run: Run | null | undefined): ThreadLineState {
  switch (run?.status) {
    case "queued":
    case "running":
      return "working"
    case "failed":
      return "failed"
    default:
      return "idle"
  }
}

export function threadDigest({
  thread,
  messages,
}: ThreadWithMessages): ThreadDigest | null {
  if (!messages.some((message) => message.is_root)) return null
  const answer = messages
    .filter((message) => !message.is_root)
    .flatMap((message) => {
      const shown = shownAnswer(message, thread)
      return shown === null ? [] : [{ by: message.actor, shown }]
    })
    .at(-1)
  const asking = messages.findLast((message) => message.run != null)
  const agent =
    asking?.run == null ? answer?.by.label : askedAgentName(asking, asking.run)
  if (agent === undefined) return null
  const waits = messages.some(({ question }) => question?.state === "open")
  const lastRun = asking?.run
  const answeredRunId = answer?.shown.finding.agent_request_id
  const isAnswered =
    answer !== undefined && (lastRun == null || lastRun.id === answeredRunId)
  const answerTitle = answer?.shown.finding.title ?? ""
  return {
    title: answerTitle === "" ? `Asked ${agent}` : answerTitle,
    state: waits ? "waiting" : isAnswered ? "done" : askedState(lastRun),
    runId: lastRun?.id ?? answeredRunId ?? null,
  }
}
