import type { ReactElement, ReactNode } from "react"
import { useInfiniteQuery, useQuery } from "@tanstack/react-query"
import { useRouteContext } from "@tanstack/react-router"
import { CircleAlertIcon, MessageCircleIcon } from "lucide-react"

import { AgentAnswerText } from "@/answers/agent-answer-text"
import { announcePaneOpening } from "@/components/dock/dock-focus"
import {
  Popover,
  PopoverContent,
  PopoverTrigger,
} from "@/components/ui/popover"
import { cn } from "@/lib/utils"
import { draftOutcome } from "@/observebase/draft"
import { observebaseRequestQuery } from "@/observebase/queries"

import { ApplyProposal } from "./apply-proposal"
import {
  chatMessagesQuery,
  oldestFirst,
  type ChatMessage,
} from "./chat-messages"
import { DraftOutcomeView } from "./draft-outcome"
import { clockTime, outcomeWord } from "./message-model"
import { MessageThreadLink, type ThreadOpensIn } from "./message-thread-link"
import { OpenSavedDashboard } from "./open-saved-dashboard"
import { threadTitles } from "./started-threads"

const aboveClass =
  "flex h-[26px] max-w-full min-w-0 items-center gap-1.5 rounded-control px-[7px] text-13 text-muted-foreground outline-none hover:bg-muted focus-visible:ring-2 focus-visible:ring-ring"

function AboveMessage({ children }: { children: ReactNode }) {
  return (
    <div className="relative flex max-w-full min-w-0 pl-3.5">
      <span
        aria-hidden="true"
        className="absolute top-[13px] -bottom-0.5 left-[3px] w-[9px] rounded-tl-lg border-t-[1.5px] border-l-[1.5px] border-ghost"
      />
      {children}
    </div>
  )
}

type Place = { chatId: string; opensIn: ThreadOpensIn }

export function ThreadResult({
  chatId,
  message,
  result,
  open,
  opensIn,
}: Place & {
  message: ChatMessage
  result: NonNullable<ChatMessage["result"]>
  open: boolean
}) {
  const { principal } = useRouteContext({ from: "/_authed" })
  const run = message.run
  const request = useQuery({
    ...observebaseRequestQuery(run?.id ?? ""),
    enabled: run !== null,
    retry: false,
  }).data
  const ended =
    run?.state === "failed" || run?.state === "canceled"
      ? outcomeWord({
          v: 1,
          root: "",
          run: { id: run.id, state: run.state, result_kind: "" },
        })
      : null
  const proposalId =
    request?.result_kind === "proposal" ? request.proposal_id : null
  const draft =
    request === undefined || request.finding != null
      ? null
      : draftOutcome(request)
  return (
    <div className="flex min-w-0 flex-col gap-0.5">
      <AboveMessage>
        <MessageThreadLink
          chatId={chatId}
          messageId={result.thread_id}
          opensIn={opensIn}
          aria-label={`Open thread: ${result.title}`}
          aria-current={open ? "true" : undefined}
          onClick={announcePaneOpening}
          className={aboveClass}
        >
          <MessageCircleIcon
            aria-hidden="true"
            className="size-3.5 flex-none"
          />
          <span className="min-w-0 truncate">{result.title}</span>
          <time dateTime={message.created_at} className="flex-none text-xs">
            {clockTime(message.created_at)}
          </time>
        </MessageThreadLink>
      </AboveMessage>
      {ended === null ? null : (
        <p className="flex items-center gap-1 text-13 text-status-critical">
          <CircleAlertIcon aria-hidden="true" className="size-3.5 flex-none" />
          {ended}
        </p>
      )}
      {draft !== null && draft.kind !== "kept" ? null : (
        <AgentAnswerText markdown={message.body} />
      )}
      {request === undefined || draft === null ? null : (
        <DraftOutcomeView
          run={request}
          mayAct={
            request.requested_by.id === principal.id && !request.read_only
          }
        />
      )}
      {request === undefined ? null : (
        <div className="mt-1.5 flex flex-wrap items-center gap-1.5 empty:hidden">
          {proposalId == null ? null : (
            <ApplyProposal proposalId={proposalId} />
          )}
          <OpenSavedDashboard run={request} size="sm" />
        </div>
      )}
    </div>
  )
}

export function UsedThreads({
  chatId,
  threadIds,
  opensIn,
}: Place & { threadIds: readonly string[] }) {
  const titles = useInfiniteQuery({
    ...chatMessagesQuery(chatId),
    enabled: false,
    select: ({ pages }) => threadTitles(oldestFirst(pages)),
  }).data
  const link = (id: string, content: ReactNode): ReactElement => (
    <MessageThreadLink
      key={id}
      chatId={chatId}
      messageId={id}
      opensIn={opensIn}
      onClick={announcePaneOpening}
      className={cn(aboveClass, "w-full")}
    >
      <MessageCircleIcon aria-hidden="true" className="size-3.5 flex-none" />
      <span className="min-w-0 truncate">{content}</span>
    </MessageThreadLink>
  )
  const titleOf = (id: string) => titles?.get(id) ?? "Thread"
  const [only] = threadIds
  if (only === undefined) return null
  return (
    <AboveMessage>
      {threadIds.length === 1 ? (
        link(only, titleOf(only))
      ) : (
        <Popover>
          <PopoverTrigger openOnHover className={aboveClass}>
            <MessageCircleIcon
              aria-hidden="true"
              className="size-3.5 flex-none"
            />
            {threadIds.length} threads
          </PopoverTrigger>
          <PopoverContent
            align="start"
            aria-label="Threads the answer used"
            className="w-[340px] max-w-(--available-width) gap-0.5 p-1.5"
          >
            {threadIds.map((id) => link(id, titleOf(id)))}
          </PopoverContent>
        </Popover>
      )}
    </AboveMessage>
  )
}
