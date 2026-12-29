import { useState } from "react"
import { useQuery } from "@tanstack/react-query"

import { useNow } from "@/components/relative-time"
import { observebaseRequestQuery } from "@/observebase/queries"
import { useRunEvents } from "@/observebase/use-run-events"
import { QuestionSlot } from "@/question/question-slot"

import { ApplyProposal } from "./apply-proposal"
import type { ChatMessage } from "./chat-messages"
import { digestTitle, repliesText } from "./message-model"
import { MessageThreadLink, type ThreadOpensIn } from "./message-thread-link"
import { OpenSavedDashboard } from "./open-saved-dashboard"
import { ThreadLine } from "./thread/thread-line"
import { threadLineState, threadLineWords } from "./thread/thread-line-state"

export function MessageThreadLine({
  chatId,
  message,
  open,
  opensIn,
}: {
  chatId: string
  message: ChatMessage
  open: boolean
  opensIn: ThreadOpensIn
}) {
  const now = useNow()
  const thread = message.thread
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
  const [askedId, setAskedId] = useState<string | null>(null)
  const asked = request?.question ?? null
  if (
    thread !== null &&
    thread.question !== null &&
    asked?.state === "open" &&
    asked.can_answer &&
    asked.id !== askedId
  ) {
    setAskedId(asked.id)
  }
  if (thread === null) return null
  const state = threadLineState(thread)
  const title = digestTitle(message, rootRequest)
  const replies =
    thread.replies === 0
      ? null
      : repliesText(thread.replies, thread.last_reply_at, now)
  const proposalId =
    state === "proposal" ? (request?.proposal_id ?? null) : null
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
      {open || asked === null || asked.id !== askedId ? null : (
        <QuestionSlot
          question={asked}
          agent={request?.scope?.custom_agent?.name ?? "Observer"}
          thread={title}
        />
      )}
      {proposalId === null && request === undefined ? null : (
        <div className="flex flex-wrap items-center gap-1.5 empty:hidden">
          {proposalId === null ? null : (
            <ApplyProposal proposalId={proposalId} />
          )}
          {request === undefined ? null : (
            <OpenSavedDashboard run={request} size="xs" />
          )}
        </div>
      )}
    </div>
  )
}
