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
  const asking = messages.find((message) => message.run != null)
  const agent =
    asking?.run == null ? answer?.by.label : askedAgentName(asking, asking.run)
  if (agent === undefined) return null
  const waits = messages.some(({ question }) => question?.state === "open")
  const answerTitle = answer?.shown.finding.title ?? ""
  return {
    title: answerTitle === "" ? `Asked ${agent}` : answerTitle,
    state: waits
      ? "waiting"
      : answer === undefined
        ? askedState(asking?.run)
        : "done",
    runId: answer?.shown.finding.agent_request_id ?? asking?.run?.id ?? null,
  }
}
