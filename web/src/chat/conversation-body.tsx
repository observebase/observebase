import { useRef, useState, type ComponentProps, type ReactNode } from "react"
import { useQueryClient } from "@tanstack/react-query"
import { useRouteContext } from "@tanstack/react-router"

import { withDayBreaks, withoutLoneToday } from "@/activity/day-label"
import { useToday } from "@/activity/timeline-list"
import { loadProblemText } from "@/api/errors"
import { chatKeys } from "@/api/keys"
import { ComposerDock } from "@/components/composer-dock"
import { rightPanelMin } from "@/components/dock/panel-width"
import { LoadProblem } from "@/components/load-problem"
import { ScrollPane } from "@/components/scroll-pane"
import { Button } from "@/components/ui/button"
import { Skeleton } from "@/components/ui/skeleton"
import { couldNotLoad } from "@/lib/copy"
import type { FeedKeeper } from "@/lib/feed-place"
import { holdsChat, runningOwnTurnId } from "@/observebase/conversation"
import type { ObservebaseRequest } from "@/observebase/queries"

import { ArchivedNote } from "./archived-note"
import { ChatMessageRow } from "./chat-message-row"
import { foldQuiet, runIdOf, useQuietRuns } from "./automated-run"
import { QuietRuns } from "./automated-run-row"
import { useChatMessages, type ChatMessage } from "./chat-messages"
import { useChatScroll } from "./chat-scroll"
import { chatWorks, isMissing, useChat, type Chat } from "./chats-queries"
import {
  ConversationComposer,
  chatSubject,
  type PageBeside,
} from "./conversation"
import { JumpToLatest } from "./jump-to-latest"
import { digestTitle, liveRuns } from "./message-model"
import type { ThreadOpensIn } from "./message-thread-link"
import { useOpenSent } from "./open-sent"
import type { ChatPanel } from "./panel-target"
import { QueuedTurnRow } from "./queued-row"
import type { ReuseText } from "./reuse-text"
import { agentReplyOf, threadsByMessage } from "./started-threads"
import { useTracePanel } from "./run-panel/use-trace-panel"
import { useThreadPlacement } from "./thread/thread-placement"
import { SharedChatComposer } from "./thread/thread-composer"

type Size = "page" | "panel"

export type AskedAbout = readonly [
  runId: string | null,
  ask: (runId: string | null) => void,
]

function MessagesSkeleton() {
  return (
    <div aria-busy="true" className="flex flex-col gap-4 pt-4">
      <Skeleton className="h-11 w-2/3" />
      <Skeleton className="h-32 w-full rounded-card" />
    </div>
  )
}

function DayRow({ label }: { label: string }) {
  return (
    <div
      role="separator"
      aria-label={label}
      className="mt-4 mb-1.5 flex items-center gap-3 text-xs text-muted-foreground"
    >
      <span aria-hidden="true" className="h-px flex-1 bg-border" />
      {label}
      <span aria-hidden="true" className="h-px flex-1 bg-border" />
    </div>
  )
}

function Frame({
  size,
  list,
  dock,
}: {
  size: Size
  list: ReactNode
  dock: ReactNode
}) {
  if (size === "page") {
    return (
      <div className="flex min-h-full w-full grow flex-col items-center">
        {list}
        {dock === null ? null : <ComposerDock>{dock}</ComposerDock>}
      </div>
    )
  }
  return (
    <>
      <ScrollPane className="flex-1">{list}</ScrollPane>
      {dock === null ? null : (
        <div className="relative flex-none pt-2 pb-1">{dock}</div>
      )}
    </>
  )
}

const listClass: Record<Size, string> = {
  page: "flex w-full max-w-chat flex-1 flex-col pt-2 pb-6 outline-none",
  panel: "flex flex-col overflow-x-clip pr-2 pb-4 outline-none",
}

function EarlierMessages({
  query,
}: {
  query: ReturnType<typeof useChatMessages>["query"]
}) {
  if (!query.hasNextPage) return null
  return (
    <Button
      type="button"
      variant="ghost"
      size="sm"
      className="self-center"
      disabled={query.isFetchingNextPage}
      onClick={() => void query.fetchNextPage()}
    >
      Earlier messages
    </Button>
  )
}

function ChatComposer({
  shared,
  chatId,
  size,
  dashboardTitle,
  ...composer
}: Omit<ComponentProps<typeof ConversationComposer>, "chatId" | "size"> & {
  shared: boolean
  chatId: string
  size: Size
}) {
  if (shared) return <SharedChatComposer chatId={chatId} />
  return (
    <ConversationComposer
      {...composer}
      chatId={chatId}
      dashboardTitle={size === "page" ? dashboardTitle : undefined}
      size={size === "page" ? "full" : "line"}
    />
  )
}

function MessagesArea({
  loading,
  emptyText,
  children,
}: {
  loading: boolean
  emptyText: string | undefined
  children: ReactNode
}) {
  if (loading) return <MessagesSkeleton />
  if (emptyText === undefined) return children
  return (
    <p className="py-6 text-center text-13 text-muted-foreground">
      {emptyText}
    </p>
  )
}

function agentOf(chat: Chat | undefined): string | null {
  return chat?.subject.kind === "agent" ? (chat.subject.id ?? null) : null
}

function queuedInChat(chat: Chat | undefined) {
  const queued = chat?.queued_turn ?? null
  return queued?.thread_id === null ? queued : null
}

function composerState(
  chat: Chat | undefined,
  turns: readonly ObservebaseRequest[]
) {
  return {
    active: turns.some(holdsChat),
    replaying: false,
    afterFinding: false,
    scoped: chat?.scope != null,
    queued: chat?.queued_turn?.state === "waiting",
  }
}

function askedRun(
  messages: readonly ChatMessage[],
  runId: string | null,
  ask: AskedAbout[1]
) {
  if (runId === null) return null
  const message = messages.find((each) => runIdOf(each) === runId)
  return {
    id: runId,
    title: message === undefined ? "This run" : digestTitle(message),
    onRemove: () => ask(null),
  }
}

function useScrollTarget(
  loaded: boolean,
  messages: readonly ChatMessage[],
  highlight: string | undefined,
  bring: string | undefined
): string | null {
  const [target, setTarget] = useState<string | null>(null)
  if (loaded && target === null) setTarget(highlight ?? "")
  const [brought, setBrought] = useState(bring)
  if (
    target !== null &&
    bring !== undefined &&
    bring !== brought &&
    messages.some((message) => message.id === bring)
  ) {
    setBrought(bring)
    setTarget(bring)
  }
  return target
}

export function ConversationBody({
  chatId,
  size,
  asks = true,
  hidden = false,
  insteadOfBox,
  panel = null,
  beside,
  opensIn,
  highlight,
  bring,
  openThreadId,
  place,
  justStarted = false,
  emptyText,
  about,
  onOpenRun,
}: {
  chatId: string
  size: Size
  asks?: boolean
  hidden?: boolean
  insteadOfBox?: ReactNode
  panel?: ChatPanel | null
  beside?: PageBeside | undefined
  opensIn?: ThreadOpensIn | undefined
  highlight?: string | undefined
  bring?: string | undefined
  openThreadId?: string | undefined
  place?: FeedKeeper | undefined
  justStarted?: boolean
  emptyText?: string
  about?: AskedAbout
  onOpenRun?: ((runId: string) => void) | undefined
}) {
  const { principal } = useRouteContext({ from: "/_authed" })
  const queryClient = useQueryClient()
  const open = useChat(chatId)
  const chat = open.data?.chat
  const turns = open.data?.turns ?? []
  const { query, messages, readOnly } = useChatMessages(chatId, chatWorks(chat))
  const list = useRef<HTMLDivElement>(null)
  const reuse = useRef<ReuseText | null>(null)
  const today = useToday()
  const { trace } = useThreadPlacement({
    otherPanels: size === "panel" ? [rightPanelMin] : [],
    besideThread: openThreadId !== undefined,
    inPlace: true,
  })
  const { openTrace, tracePanel } = useTracePanel(trace, chatId, { hidden })
  const ownAbout = useState<string | null>(null)
  const [askedRunId, askAbout] = about ?? ownAbout
  const agentId = agentOf(chat)
  const quiet = useQuietRuns(agentId, messages)
  const target = useScrollTarget(
    query.data !== undefined,
    messages,
    highlight,
    bring
  )
  const { pinToEnd, away } = useChatScroll(list, target, { place })
  const openSent = useOpenSent(() => {
    pinToEnd()
    void queryClient.invalidateQueries({ queryKey: chatKeys.messages(chatId) })
  })

  if (query.isError && query.data === undefined) {
    return (
      <div className="mx-auto w-full max-w-chat">
        <LoadProblem
          title={couldNotLoad("this chat")}
          detail={loadProblemText(query.error)}
          retrying={query.isFetching}
          onRetry={() => void query.refetch()}
        />
      </div>
    )
  }

  const writes = !readOnly && asks
  const running = runningOwnTurnId(turns, principal.id)
  const queued = writes ? queuedInChat(chat) : null
  const shared =
    chat === undefined ? isMissing(open.error) : chat.visibility === "shared"
  const rows = foldQuiet(
    withoutLoneToday(
      withDayBreaks(
        messages.map((message) => ({
          key: message.id,
          at: message.created_at,
          message,
        })),
        today
      )
    ),
    (row) =>
      row.kind !== "day" &&
      quiet.has(row.entry.key) &&
      row.entry.key !== target &&
      row.entry.key !== openThreadId &&
      row.entry.message.automated?.trigger !== "run_now"
  )
  const live = liveRuns(messages)
  const started = threadsByMessage(messages)
  const asking = messages.findLast(
    ({ question }) => question?.state === "open" && question.can_answer
  )
  const drawn = (message: ChatMessage) => (
    <ChatMessageRow
      key={message.id}
      chatId={chatId}
      message={message}
      group={shared}
      highlighted={message.id === highlight && message.id !== openThreadId}
      threadOpen={message.id === openThreadId}
      openThreadId={openThreadId}
      startedThreads={started.get(message.id)}
      {...agentReplyOf(messages, message)}
      opensIn={
        message.automated === null || agentId === null
          ? opensIn
          : { kind: "agent", customAgentId: agentId }
      }
      onAskAboutRun={
        writes && insteadOfBox === undefined ? askAbout : undefined
      }
      liveRunId={live.get(message.id)}
      stoppedByComposer={writes ? running : undefined}
      onReuse={writes ? (text) => reuse.current?.(text) : undefined}
      onOpenRun={onOpenRun ?? openTrace}
    />
  )

  const ownBox =
    chat?.archived === true ? (
      <ArchivedNote chatId={chatId} />
    ) : writes ? (
      <>
        <JumpToLatest shown={away} onJump={pinToEnd} />
        <ChatComposer
          shared={shared}
          reuse={reuse}
          runningRequestId={running}
          chatId={chatId}
          subject={chatSubject(chat)}
          dashboardTitle={chat?.dashboard_title ?? undefined}
          panel={panel}
          beside={beside}
          run={askedRun(messages, askedRunId, askAbout)}
          askedBy={asking?.actor.label}
          state={composerState(chat, turns)}
          size={size}
          autoFocus={justStarted}
          onSent={openSent}
        />
      </>
    ) : null

  return (
    <>
      {tracePanel}
      <Frame
        size={size}
        list={
          <div
            ref={list}
            role="region"
            aria-label="Conversation"
            tabIndex={-1}
            className={listClass[size]}
          >
            <EarlierMessages query={query} />
            <MessagesArea
              loading={target === null}
              emptyText={messages.length === 0 ? emptyText : undefined}
            >
              {rows.map((row) => {
                if (row.kind === "day") {
                  return <DayRow key={row.key} label={row.label} />
                }
                if (row.kind === "quiet") {
                  const runs = row.rows.flatMap((each) =>
                    each.kind === "day" ? [] : [each.entry.message]
                  )
                  return (
                    <QuietRuns
                      key={`quiet-${runs[0]?.id ?? ""}`}
                      messages={runs}
                    >
                      {runs.map(drawn)}
                    </QuietRuns>
                  )
                }
                return drawn(row.entry.message)
              })}
            </MessagesArea>
            {queued === null ? null : (
              <QueuedTurnRow
                chatId={chatId}
                queued={queued}
                onHandBack={(text) => reuse.current?.(text)}
                runningId={running}
              />
            )}
          </div>
        }
        dock={insteadOfBox === undefined ? ownBox : insteadOfBox}
      />
    </>
  )
}
