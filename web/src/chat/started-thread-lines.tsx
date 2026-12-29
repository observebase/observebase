import { firstLine } from "@/runs/claims-model"
import { useQuery } from "@tanstack/react-query"

import { observebaseRequestQuery } from "@/observebase/queries"
import { waitingWords } from "@/question/question-model"
import { QuestionSlot } from "@/question/question-slot"

import { isWorking } from "./chat-messages"
import { outcomeWord } from "./message-model"
import { MessageThreadLink, type ThreadOpensIn } from "./message-thread-link"
import {
  startedDigest,
  startedMood,
  startedTitle,
  type StartedThread,
} from "./started-threads"
import { StopThreadsButton } from "./stop-threads"
import { ThreadLine } from "./thread/thread-line"
import { useQuestionHere } from "./use-question-here"

const catchUpMs = 2_000

function StartedThreadLine({
  chatId,
  thread,
  siblings,
  open,
  opensIn,
}: {
  chatId: string
  thread: StartedThread
  siblings: readonly StartedThread[]
  open: boolean
  opensIn: ThreadOpensIn
}) {
  const waits = thread.state === "input_required"
  const request = useQuery({
    ...observebaseRequestQuery(thread.run_id),
    enabled: isWorking(thread.state),
    retry: false,
    refetchInterval: (query) =>
      waits && query.state.data?.state !== thread.state ? catchUpMs : false,
  }).data
  const question = useQuestionHere(request?.question ?? null, waits)
  const title = startedTitle(thread)
  const mood = startedMood(thread)
  return (
    <div className="flex max-w-full min-w-0 flex-col items-start gap-1.5">
      <ThreadLine
        threadId={thread.thread_id}
        title={title}
        label={`Open thread: ${title}`}
        state={mood}
        words={
          waits
            ? waitingWords(request?.question)
            : mood === "failed"
              ? outcomeWord(startedDigest(thread))
              : null
        }
        open={open}
        trigger={
          <MessageThreadLink
            chatId={chatId}
            messageId={thread.thread_id}
            opensIn={opensIn}
          />
        }
        runId={thread.run_id}
        note={thread.result === null ? null : firstLine(thread.result)}
        stopAll={<StopThreadsButton chatId={chatId} threads={siblings} />}
      />
      {open || question === null ? null : (
        <QuestionSlot
          question={question}
          agent={request?.scope?.custom_agent?.name ?? "Observer"}
          thread={title}
        />
      )}
    </div>
  )
}

export function StartedThreadLines({
  chatId,
  threads,
  openThreadId,
  opensIn,
}: {
  chatId: string
  threads: readonly StartedThread[]
  openThreadId: string | undefined
  opensIn: ThreadOpensIn
}) {
  return (
    <div role="group" aria-label="Threads" className="min-w-0">
      {threads.map((thread) => (
        <StartedThreadLine
          key={thread.thread_id}
          chatId={chatId}
          thread={thread}
          siblings={threads}
          open={thread.thread_id === openThreadId}
          opensIn={opensIn}
        />
      ))}
    </div>
  )
}
