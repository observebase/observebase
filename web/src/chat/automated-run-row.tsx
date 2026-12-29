import { useState, type ReactNode } from "react"
import {
  CalendarClockIcon,
  ChevronDownIcon,
  MessageSquareIcon,
} from "lucide-react"

import { AuthorMark } from "@/components/author-mark"
import { announcePaneOpening } from "@/components/dock/dock-focus"
import { Button } from "@/components/ui/button"
import { markOf } from "@/lib/author"
import { cn } from "@/lib/utils"

import {
  quietText,
  runIdOf,
  runStateWord,
  triggerText,
  type Automated,
} from "./automated-run"
import type { ChatMessage } from "./chat-messages"
import { clockTime } from "./message-model"
import { MessageThreadLine } from "./message-thread-line"
import { MessageThreadLink, type ThreadOpensIn } from "./message-thread-link"
import { threadOfLastRun } from "./started-threads"
import { threadLineAttribute } from "./thread/thread-line-element"
import { threadLineState } from "./thread/thread-line-state"

function Result({
  message,
  automated,
  threadOpen,
  opensIn,
}: {
  message: ChatMessage
  automated: Automated
  threadOpen: boolean
  opensIn: ThreadOpensIn
}) {
  const thread = threadOfLastRun(message)
  if (thread === null) {
    const state = runStateWord(automated)
    return state === undefined ? null : (
      <p className="text-sm text-muted-foreground">{state}</p>
    )
  }
  const answer = thread.digest?.answer
  const title = answer?.title ?? ""
  if (title === "" || threadLineState(thread) !== "done") {
    return (
      <MessageThreadLine
        chatId={message.chat_id}
        message={message}
        open={threadOpen}
        opensIn={opensIn}
      />
    )
  }
  return (
    <>
      <MessageThreadLink
        chatId={message.chat_id}
        messageId={message.id}
        opensIn={opensIn}
        aria-label={`Open thread: ${title}`}
        aria-current={threadOpen ? "true" : undefined}
        onClick={announcePaneOpening}
        {...{ [threadLineAttribute]: message.id }}
        className="rounded-control text-sm font-semibold wrap-anywhere outline-none hover:underline focus-visible:ring-2 focus-visible:ring-ring"
      >
        {title}
      </MessageThreadLink>
      {answer?.leading_cause ? (
        <p className="text-sm leading-[1.55] wrap-anywhere">
          {answer.leading_cause}
        </p>
      ) : null}
    </>
  )
}

export function AutomatedRunRow({
  message,
  automated,
  highlighted,
  threadOpen,
  opensIn,
  onAsk,
}: {
  message: ChatMessage
  automated: Automated
  highlighted: boolean
  threadOpen: boolean
  opensIn: ThreadOpensIn
  onAsk?: ((runId: string) => void) | undefined
}) {
  const time = clockTime(message.created_at)
  const runId = runIdOf(message)
  return (
    <article
      data-request={message.id}
      aria-label={`${message.actor.label}, ${time}`}
      className={cn(
        "-mx-3 flex gap-2.5 rounded-card px-3 pt-1.5 pb-1",
        highlighted && "bg-muted"
      )}
    >
      <div className="pt-px">
        <AuthorMark mark={markOf(message.actor)} />
      </div>
      <div className="flex min-w-0 flex-1 flex-col items-start gap-0.5">
        <div className="flex max-w-full min-w-0 items-baseline gap-2 text-xs text-muted-foreground">
          <span className="min-w-0 wrap-anywhere">{triggerText(message)}</span>
          <time dateTime={message.created_at} className="flex-none">
            {time}
          </time>
        </div>
        <Result
          message={message}
          automated={automated}
          threadOpen={threadOpen}
          opensIn={opensIn}
        />
        {onAsk === undefined || runId === null ? null : (
          <Button
            type="button"
            variant="ghost"
            size="xs"
            className="-ml-2 text-muted-foreground"
            onClick={() => onAsk(runId)}
          >
            <MessageSquareIcon aria-hidden="true" />
            Ask about this
          </Button>
        )}
      </div>
    </article>
  )
}

export function QuietRuns({
  messages,
  children,
}: {
  messages: readonly ChatMessage[]
  children: ReactNode
}) {
  const [shown, setShown] = useState(false)
  return (
    <>
      <Button
        type="button"
        variant="ghost"
        size="sm"
        aria-expanded={shown}
        className="-ml-1 self-start font-normal text-muted-foreground"
        onClick={() => setShown((now) => !now)}
      >
        <CalendarClockIcon aria-hidden="true" />
        {quietText(messages)}
        <ChevronDownIcon
          aria-hidden="true"
          className={cn(shown && "rotate-180")}
        />
      </Button>
      {shown ? children : null}
    </>
  )
}
