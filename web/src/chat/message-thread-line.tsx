import { useQuery } from "@tanstack/react-query"

import { useNow } from "@/components/relative-time"
import {
  observebaseRequestQuery,
  type ObservebaseRequest,
} from "@/observebase/queries"
import { useRunEvents } from "@/observebase/use-run-events"
import { QuestionSlot } from "@/question/question-slot"

import { ApplyProposal } from "./apply-proposal"
import type { ChatMessage } from "./chat-messages"
import { digestTitle, repliesText } from "./message-model"
import { MessageThreadLink, type ThreadOpensIn } from "./message-thread-link"
import { OpenSavedDashboard } from "./open-saved-dashboard"
import { threadOfLastRun } from "./started-threads"
import { ThreadLine } from "./thread/thread-line"
import { threadLineState, threadLineWords } from "./thread/thread-line-state"
import { useQuestionHere } from "./use-question-here"

function ThreadActions({
  state,
  request,
}: {
  state: ReturnType<typeof threadLineState>
  request: ObservebaseRequest | undefined
}) {
  if (request === undefined) return null
  return (
    <div className="flex flex-wrap items-center gap-1.5 empty:hidden">
      {state === "proposal" && request.proposal_id !== null ? (
        <ApplyProposal proposalId={request.proposal_id} />
      ) : null}
      <OpenSavedDashboard run={request} size="xs" />
    </div>
  )
}

export function MessageThreadLine({
  chatId,
  message,
  open,
  opensIn,
  offersActions = true,
}: {
  chatId: string
  message: ChatMessage
  open: boolean
  opensIn: ThreadOpensIn
  offersActions?: boolean
}) {
  const now = useNow()
  const thread = threadOfLastRun(message)
  const runId = thread?.digest?.run?.id ?? message.run?.id ?? ""
  const request = useQuery({
    ...observebaseRequestQuery(runId),
    enabled: runId !== "",
    retry: false,
  }).data
  const rootRunId = message.run?.id ?? ""
  const rootRequest = useQuery({
    ...observebaseRequestQuery(rootRunId),
    enabled: rootRunId !== "",
    retry: false,
  }).data
  useRunEvents(request)
  const question = useQuestionHere(
    request?.question ?? null,
    thread !== null && thread.question !== null
  )
  if (thread === null) return null
  const state = threadLineState(thread)
  const title = digestTitle(message, rootRequest)
  const replies =
    thread.replies === 0
      ? null
      : repliesText(thread.replies, thread.last_reply_at, now)
  return (
    <div className="flex max-w-full min-w-0 flex-col items-start gap-1.5">
      <ThreadLine
        threadId={message.id}
        title={title}
        label={`Open thread: ${title}`}
        state={state}
        words={threadLineWords(state, thread, now)}
        open={open}
        trigger={
          <MessageThreadLink
            chatId={chatId}
            messageId={message.id}
            opensIn={opensIn}
          />
        }
        runId={runId === "" ? null : runId}
        note={thread.question?.text ?? replies}
      />
      {open || question === null ? null : (
        <QuestionSlot
          question={question}
          agent={request?.scope?.custom_agent?.name ?? "Observer"}
          thread={title}
        />
      )}
      {offersActions ? <ThreadActions state={state} request={request} /> : null}
    </div>
  )
}
