import {
  useContext,
  useEffect,
  useId,
  useRef,
  type ReactNode,
  type Ref,
} from "react"
import { createPortal } from "react-dom"
import { useQuery } from "@tanstack/react-query"
import { ArrowLeftIcon, MessageCircleIcon, XIcon } from "lucide-react"

import { loadProblemText } from "@/api/errors"
import { useThreads } from "@/comments/thread-queries"
import { announcePaneOpening, useDockFocus } from "@/components/dock/dock-focus"
import { DockPanel } from "@/components/dock/dock-panel"
import { LoadProblem } from "@/components/load-problem"
import { useNow } from "@/components/relative-time"
import { Button } from "@/components/ui/button"
import { Skeleton } from "@/components/ui/skeleton"
import { couldNotLoad } from "@/lib/copy"
import { formatShortRelative } from "@/lib/time"
import { cn } from "@/lib/utils"
import { observebaseRequestQuery } from "@/observebase/queries"
import { PhoneHeader } from "@/shell/phone-header"
import { PanelHostContext } from "@/shell/side-panel"
import { TopRowLead } from "@/shell/top-row-lead"
import { TopRowTitle, topRowTitleClass } from "@/shell/top-row-title"

import { useChatMessages } from "../chat-messages"
import { useChat } from "../chats-queries"
import { MessageThreadLink, type ThreadOpensIn } from "../message-thread-link"
import { StopThreadsButton } from "../stop-threads"
import type { StartedThread } from "../started-threads"
import { useFoldSidebar } from "@/shell/use-fold-sidebar"
import { StateMark } from "./thread-line"
import {
  chatThreads,
  discussionThreads,
  groupThreads,
  threadsOfChat,
  type ListedThread,
} from "./thread-list-model"
import { closeThreadList } from "./thread-list-store"

const initialWidth = 400

export type ThreadListSource =
  | { kind: "chat"; chatId: string; opensIn: ThreadOpensIn }
  | {
      kind: "discussion"
      target: string
      onOpen: (threadId: string) => void
    }

type Look =
  | { at: "beside"; foldsSidebar: boolean }
  | {
      at: "card"
      headingId: string
      headingRef: Ref<HTMLHeadingElement>
    }
  | { at: "page" }

const rowClass =
  "flex w-full min-w-0 items-start gap-2.5 rounded-[10px] px-2.5 py-[9px] text-left outline-none hover:bg-muted focus-visible:ring-2 focus-visible:ring-ring"

function RowText({ thread, now }: { thread: ListedThread; now: number }) {
  const { state, waitingRunId, titleRunId } = thread
  const question = useQuery({
    ...observebaseRequestQuery(waitingRunId ?? ""),
    enabled: waitingRunId !== null,
    retry: false,
  }).data?.question
  const titleRun = useQuery({
    ...observebaseRequestQuery(titleRunId ?? ""),
    enabled: titleRunId !== null,
    retry: false,
  }).data
  const detail =
    waitingRunId === null
      ? thread.detail
      : (question?.questions[0]?.question ?? thread.detail)
  return (
    <>
      <span className="grid h-5 w-4 flex-none place-items-center text-muted-foreground">
        {state === "idle" ? (
          <MessageCircleIcon aria-hidden="true" className="size-3.5" />
        ) : (
          <StateMark state={state} />
        )}
      </span>
      <span className="flex min-w-0 flex-1 flex-col">
        <span className="truncate text-[13.5px] leading-5 font-medium">
          {titleRun?.finding?.title ?? thread.title}
        </span>
        <span className="truncate text-[12.5px] text-muted-foreground empty:hidden">
          {detail}
        </span>
      </span>
      <time
        dateTime={thread.at}
        className="flex-none text-xs leading-5 text-muted-foreground"
      >
        {formatShortRelative(thread.at, now)}
      </time>
    </>
  )
}

function Groups({
  threads,
  row,
  stopAll,
}: {
  threads: readonly ListedThread[]
  row: (thread: ListedThread, text: ReactNode) => ReactNode
  stopAll?: ReactNode
}) {
  const now = useNow()
  const id = useId()
  if (threads.length === 0) {
    return (
      <p className="px-2.5 text-13 text-muted-foreground">No threads yet</p>
    )
  }
  return groupThreads(threads).map(({ label, threads: inGroup }) => (
    <section
      key={label}
      aria-labelledby={`${id}-${label}`}
      className="flex flex-col gap-0.5"
    >
      <div className="flex min-h-7 items-center gap-2 px-2.5">
        <h3
          id={`${id}-${label}`}
          className="mr-auto text-[12.5px] font-medium text-muted-foreground"
        >
          {label} <span className="tabular-nums">{inGroup.length}</span>
        </h3>
        {label === "Working" ? stopAll : null}
      </div>
      <ul>
        {inGroup.map((thread) => (
          <li key={thread.id}>
            {row(thread, <RowText thread={thread} now={now} />)}
          </li>
        ))}
      </ul>
    </section>
  ))
}

function Problem({
  query,
}: {
  query: {
    error: Error | null
    isFetching: boolean
    refetch: () => Promise<unknown>
  }
}) {
  return (
    <LoadProblem
      title={couldNotLoad("the threads")}
      detail={loadProblemText(query.error)}
      retrying={query.isFetching}
      onRetry={() => void query.refetch()}
    />
  )
}

function loadedThreads(
  messages: readonly { threads: readonly StartedThread[] }[]
): StartedThread[] {
  return messages.flatMap((message) => message.threads)
}

function ChatThreadList({
  chatId,
  opensIn,
}: {
  chatId: string
  opensIn: ThreadOpensIn
}) {
  const { query, messages, readOnly } = useChatMessages(chatId, false)
  const total = useChat(chatId).data?.chat.threads.total
  const threads = chatThreads(messages, readOnly)
  const { hasNextPage, isFetching, isFetchNextPageError } = query
  const { fetchNextPage } = query
  const incomplete =
    hasNextPage && (total === undefined || threadsOfChat(threads) < total)
  const loadsMore =
    incomplete && total !== undefined && !isFetching && !isFetchNextPageError
  useEffect(() => {
    if (loadsMore) void fetchNextPage({ cancelRefetch: false })
  }, [loadsMore, fetchNextPage])
  if (query.data === undefined && query.isError)
    return <Problem query={query} />
  if (threads.length === 0 && (query.isPending || incomplete)) {
    return <Skeleton aria-busy="true" className="h-24 rounded-card" />
  }
  return (
    <>
      <Groups
        threads={threads}
        stopAll={
          readOnly ? null : (
            <StopThreadsButton
              chatId={chatId}
              threads={loadedThreads(messages)}
            />
          )
        }
        row={(thread, text) => (
          <MessageThreadLink
            chatId={thread.otherChatId ?? chatId}
            messageId={thread.id}
            opensIn={opensIn}
            onClick={announcePaneOpening}
            className={rowClass}
          >
            {text}
          </MessageThreadLink>
        )}
      />
      {isFetchNextPageError ? <Problem query={query} /> : null}
    </>
  )
}

function DiscussionThreadList({
  target,
  onOpen,
}: {
  target: string
  onOpen: (threadId: string) => void
}) {
  const query = useThreads(target)
  if (query.isPending) {
    return <Skeleton aria-busy="true" className="h-24 rounded-card" />
  }
  if (query.isError && query.threads.length === 0) {
    return <Problem query={query} />
  }
  return (
    <Groups
      threads={discussionThreads(query.threads)}
      row={(thread, text) => (
        <button
          type="button"
          onClick={() => {
            announcePaneOpening()
            onOpen(thread.id)
          }}
          className={rowClass}
        >
          {text}
        </button>
      )}
    />
  )
}

function PaneTop({
  headingId,
  headingRef,
  scope,
  backLabel,
  onClose,
}: {
  headingId: string
  headingRef: Ref<HTMLHeadingElement>
  scope: string | null
  backLabel: string | null
  onClose: () => void
}) {
  return (
    <header
      className={cn(
        "flex h-header flex-none items-center gap-2 pr-3 narrow:h-header-phone",
        backLabel === null ? "pl-5" : "pl-3"
      )}
    >
      {backLabel === null ? null : (
        <Button
          type="button"
          variant="ghost"
          size="icon-sm"
          aria-label={backLabel}
          title={backLabel}
          onClick={onClose}
        >
          <ArrowLeftIcon aria-hidden="true" />
        </Button>
      )}
      <h2
        id={headingId}
        ref={headingRef}
        tabIndex={-1}
        className="text-sm font-semibold outline-none"
      >
        Threads
      </h2>
      {scope === null ? null : (
        <span className="text-xs text-muted-foreground">{scope}</span>
      )}
      {backLabel !== null ? null : (
        <Button
          type="button"
          variant="ghost"
          size="icon-sm"
          aria-label="Close threads"
          title="Close threads"
          className="ml-auto"
          onClick={onClose}
        >
          <XIcon aria-hidden="true" />
        </Button>
      )}
    </header>
  )
}

function PageTop({ backLabel }: { backLabel: string }) {
  return (
    <>
      <TopRowLead>
        <Button
          type="button"
          variant="ghost"
          size="icon-xs"
          className="mr-1 -ml-1.5"
          aria-label={backLabel}
          onClick={closeThreadList}
        >
          <ArrowLeftIcon aria-hidden="true" />
        </Button>
      </TopRowLead>
      <TopRowTitle>
        <h1 className={topRowTitleClass}>Threads</h1>
      </TopRowTitle>
      <PhoneHeader>
        <header className="sticky top-0 z-10 hidden h-header-phone flex-none items-center gap-1 bg-background px-2 narrow:flex">
          <Button
            type="button"
            variant="ghost"
            size="icon-touch"
            aria-label={backLabel}
            onClick={closeThreadList}
          >
            <ArrowLeftIcon aria-hidden="true" className="size-5" />
          </Button>
          <h1 className="text-[15px] font-semibold">Threads</h1>
        </header>
      </PhoneHeader>
    </>
  )
}

function BesideList({
  scope,
  foldsSidebar,
  children,
}: {
  scope: string | null
  foldsSidebar: boolean
  children: ReactNode
}) {
  useFoldSidebar(foldsSidebar)
  const host = useContext(PanelHostContext)
  const headingId = useId()
  const heading = useRef<HTMLHeadingElement>(null)
  const pane = useRef<HTMLElement>(null)
  const { close } = useDockFocus({ pane, heading, onClose: closeThreadList })
  if (host === null) return null
  return createPortal(
    <DockPanel
      ref={pane}
      panelKey="thread"
      labelledBy={headingId}
      size={{ kind: "thread", name: "the threads", initial: initialWidth }}
      stacked="beside"
    >
      <PaneTop
        headingId={headingId}
        headingRef={heading}
        scope={scope}
        backLabel={null}
        onClose={close}
      />
      {children}
    </DockPanel>,
    host
  )
}

function useFocusIfLost(elementId: string, active: boolean) {
  useEffect(() => {
    if (active && document.activeElement === document.body) {
      document.getElementById(elementId)?.focus()
    }
  }, [elementId, active])
}

export default function ThreadList({
  source,
  look,
  backLabel,
}: {
  source: ThreadListSource
  look: Look
  backLabel: string
}) {
  const pageId = useId()
  useFocusIfLost(
    look.at === "card" ? look.headingId : pageId,
    look.at !== "beside"
  )
  const list =
    source.kind === "chat" ? (
      <ChatThreadList chatId={source.chatId} opensIn={source.opensIn} />
    ) : (
      <DiscussionThreadList target={source.target} onOpen={source.onOpen} />
    )
  const body = (
    <div className="flex min-h-0 flex-1 flex-col gap-[18px] overflow-auto px-2.5 py-3">
      {list}
    </div>
  )
  const scope = source.kind === "discussion" ? "in this discussion" : null
  switch (look.at) {
    case "beside":
      return (
        <BesideList scope={scope} foldsSidebar={look.foldsSidebar}>
          {body}
        </BesideList>
      )
    case "card":
      return (
        <>
          <PaneTop
            headingId={look.headingId}
            headingRef={look.headingRef}
            scope={scope}
            backLabel={backLabel}
            onClose={closeThreadList}
          />
          {body}
        </>
      )
    case "page":
      return (
        <div
          id={pageId}
          role="region"
          aria-label="Threads"
          tabIndex={-1}
          className="mx-auto flex w-full max-w-[820px] flex-col outline-none"
        >
          <PageTop backLabel={backLabel} />
          {body}
        </div>
      )
  }
}
