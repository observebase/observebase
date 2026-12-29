import { useState, type ReactNode } from "react"
import { useQuery } from "@tanstack/react-query"
import {
  CalendarClockIcon,
  ChevronDownIcon,
  MessageSquareIcon,
} from "lucide-react"

import { AuthorMark } from "@/components/author-mark"
import { Button } from "@/components/ui/button"
import { customAgentMark, markOf } from "@/lib/author"
import { cn } from "@/lib/utils"
import { waitingWords } from "@/question/question-model"
import { observebaseRequestQuery } from "@/observebase/queries"
import { FigureText } from "@/answers/figure-text"
import { firstLine } from "@/runs/claims-model"
import { customAgentQuery } from "@/studio/queries"

import {
  quietText,
  runIdOf,
  runStateWord,
  triggerText,
  type Automated,
} from "./automated-run"
import { isWorking, type ChatMessage } from "./chat-messages"
import { shownOnHoverClass } from "./message-action-class"
import { clockTime, digestTitle } from "./message-model"
import { MessageThreadLine } from "./message-thread-line"
import { MessageThreadLink, type ThreadOpensIn } from "./message-thread-link"
import { threadOfLastRun } from "./started-threads"
import { ThreadLine } from "./thread/thread-line"
import { threadLineState } from "./thread/thread-line-state"
import { useRunUntilEnded } from "./use-run-until-ended"

function useAutomatedAgentName(
  message: ChatMessage,
  opensIn: ThreadOpensIn
): string | undefined {
  const agentId = opensIn.kind === "agent" ? opensIn.customAgentId : ""
  const agent = useQuery({
    ...customAgentQuery(agentId),
    enabled: agentId !== "",
  }).data
  if (agent !== undefined) return agent.name
  return message.actor.kind === "agent" ? message.actor.label : undefined
}

const workingText =
  "I'm working on this in a thread. The result comes here when it ends."

function WorkingRun({
  message,
  runId,
  threadOpen,
  opensIn,
}: {
  message: ChatMessage
  runId: string
  threadOpen: boolean
  opensIn: ThreadOpensIn
}) {
  const request = useRunUntilEnded(message.chat_id, runId)
  const title = digestTitle(message)
  const asked = request?.state === "input_required"
  return (
    <>
      <p className="text-sm leading-[1.55]">{workingText}</p>
      <ThreadLine
        threadId={message.id}
        title={title}
        label={`Open thread: ${title}`}
        state={asked ? "waiting" : "working"}
        words={asked ? waitingWords(null) : null}
        open={threadOpen}
        trigger={
          <MessageThreadLink
            chatId={message.chat_id}
            messageId={message.id}
            opensIn={opensIn}
          />
        }
        runId={runId}
      />
    </>
  )
}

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
  const answeredRunId = thread?.digest?.run?.id ?? ""
  const finding = useQuery({
    ...observebaseRequestQuery(answeredRunId),
    enabled: answeredRunId !== "",
    retry: false,
  }).data?.finding
  const runId = runIdOf(message)
  if (
    thread === null &&
    runId !== null &&
    automated.state !== null &&
    isWorking(automated.state)
  ) {
    return (
      <WorkingRun
        message={message}
        runId={runId}
        threadOpen={threadOpen}
        opensIn={opensIn}
      />
    )
  }
  if (thread === null) {
    const state = runStateWord(automated)
    return state === undefined ? null : (
      <p className="text-sm text-muted-foreground">{state}</p>
    )
  }
  const state = threadLineState(thread)
  const answer = thread.digest?.answer
  const said =
    state === "working"
      ? workingText
      : state === "done"
        ? answer?.leading_cause ||
          firstLine(finding?.markdown ?? "") ||
          answer?.title ||
          ""
        : ""
  return (
    <>
      {said === "" ? null : (
        <p className="text-sm leading-[1.55] wrap-anywhere">
          <FigureText text={said} />
        </p>
      )}
      <MessageThreadLine
        chatId={message.chat_id}
        message={message}
        open={threadOpen}
        opensIn={opensIn}
      />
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
  const agentName = useAutomatedAgentName(message, opensIn)
  return (
    <article
      data-request={message.id}
      aria-label={`${message.actor.label}, ${time}`}
      className={cn(
        "group/message -mx-3 flex gap-2.5 rounded-card px-3 pt-1.5 pb-1",
        highlighted && "point-out"
      )}
    >
      <div className="pt-px">
        <AuthorMark
          mark={
            agentName === undefined
              ? markOf(message.actor)
              : customAgentMark(agentName)
          }
        />
      </div>
      <div className="flex min-w-0 flex-1 flex-col items-start gap-0.5">
        <div className="flex max-w-full min-w-0 flex-wrap items-baseline gap-x-2 text-xs text-muted-foreground">
          {agentName === undefined ? null : (
            <span className="flex-none text-13 font-semibold text-foreground">
              {agentName}
            </span>
          )}
          <span className="min-w-0 wrap-anywhere first-letter:uppercase">
            {triggerText(message)}
          </span>
          <time dateTime={message.created_at} className="flex-none">
            {time}
          </time>
          {onAsk === undefined || runId === null ? null : (
            <Button
              type="button"
              variant="ghost"
              size="xs"
              className={cn("-my-1 flex-none", shownOnHoverClass)}
              onClick={() => onAsk(runId)}
            >
              <MessageSquareIcon aria-hidden="true" />
              Ask about this
            </Button>
          )}
        </div>
        <Result
          message={message}
          automated={automated}
          threadOpen={threadOpen}
          opensIn={opensIn}
        />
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
