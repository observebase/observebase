import {
  useImperativeHandle,
  useMemo,
  useRef,
  type ComponentProps,
  type ReactNode,
  type Ref,
  type RefObject,
} from "react"
import { useRouteContext } from "@tanstack/react-router"
import { ChevronDownIcon, ChevronRightIcon } from "lucide-react"

import { withDayBreaks } from "@/activity/day-label"
import {
  DayBreakRow,
  useStickToBottom,
  useToday,
} from "@/activity/timeline-list"
import { sentence } from "@/api/errors"
import { isOwnMessage } from "@/chat/message-model"
import { threadParticipants } from "@/comments/mentions"
import {
  useThreads,
  type Message,
  type ThreadWithMessages,
} from "@/comments/thread-queries"
import { AuthorStack } from "@/components/author-mark"
import { ComposerDock } from "@/components/composer-dock"
import { LoadProblem } from "@/components/load-problem"
import { ScrollPane } from "@/components/scroll-pane"
import { Button } from "@/components/ui/button"
import { Skeleton } from "@/components/ui/skeleton"
import { useCommentAsk } from "@/conversation/comment-ask"
import { threadPlace, ungated, type GateInput } from "@/conversation/delivery"
import { subjectOf } from "@/conversation/send-plan"
import {
  participantsLabel,
  threadParticipantsOf,
} from "@/conversation/thread-participants"
import { useComposer } from "@/conversation/use-composer"
import { couldNotLoad } from "@/lib/copy"
import type { FeedKeeper } from "@/lib/feed-place"
import { liveRegionText } from "@/lib/live-region"
import { cn } from "@/lib/utils"
import { useLoadedRichField } from "@/message-field/rich-field-ready"
import type { TextField } from "@/message-field/text-field"

import { ChangeRow, PageEditsRow } from "./change-rows"
import {
  commentThreadOf,
  disabledReasonOf,
  FeedComposer,
  ReadOnlyNote,
  spotOf,
  useWantedFocus,
  type ComposerAbout,
  type WantedFocus,
} from "./discussion-composer"
import {
  DiscussionMessage,
  type DiscussionBlocks,
  type MessageActions,
} from "./discussion-message"
import {
  showsRun,
  type DiscussionChange,
  type DiscussionRow,
} from "./discussion-model"
import {
  useDiscussionRows,
  useNewMessageNotice,
  useReplying,
} from "./use-discussion-rows"

type DiscussionFeedProps = {
  target: string
  emptyText: string
  changes?: {
    entries: readonly DiscussionChange[]
    onSelect: (subjectId: string) => void
  }
  blocks?: DiscussionBlocks
  messageActions?: MessageActions
  readOnlyAction?: ReactNode
  focusedThreadId?: string | undefined
  openThreadId?: string | undefined
  place?: FeedKeeper | undefined
  onOpenThread?: ((threadId: string) => void) | undefined
  zone?: string | undefined
  composerRef?: Ref<TextField | null>
  focus?: WantedFocus
  draft?: { value: string; onChange: (text: string) => void }
  gate?: Partial<GateInput>
  notice?: ReactNode
  runningRequestId?: string | undefined
  about?: ComposerAbout
  onlyYou?: boolean
}

type DiscussionProps = Omit<
  DiscussionFeedProps,
  "changes" | "blocks" | "readOnlyAction"
> & {
  className?: string
}

function LoadingRows() {
  return (
    <div aria-busy="true" className="flex flex-col gap-4 px-4 py-3">
      {[0, 1, 2].map((row) => (
        <div key={row} className="flex gap-2.5">
          <Skeleton className="size-6 flex-none rounded-full" />
          <div className="flex flex-1 flex-col gap-1.5">
            <Skeleton className="h-3.5 w-24" />
            <Skeleton className="h-3.5 w-full" />
          </div>
        </div>
      ))}
    </div>
  )
}

function UnreadFeed({
  query: { isPending, error, isFetching, refetch },
}: {
  query: ReturnType<typeof useThreads>
}) {
  if (isPending) return <LoadingRows />
  return (
    <div className="px-4 py-3">
      <LoadProblem
        title={couldNotLoad("the discussion")}
        detail={sentence(error instanceof Error ? error.message : "")}
        retrying={isFetching}
        onRetry={() => void refetch()}
      />
    </div>
  )
}

type SharedMessageProps = Omit<
  ComponentProps<typeof DiscussionMessage>,
  "message" | "verb" | "home" | "onReply"
>

function FeedRows({
  listRef,
  rows,
  threads,
  shared,
  onReply,
  onSelectChange,
}: {
  listRef: RefObject<HTMLOListElement | null>
  rows: readonly DiscussionRow[]
  threads: readonly ThreadWithMessages[]
  shared: SharedMessageProps
  onReply: (message: Message) => void
  onSelectChange: ((subjectId: string) => void) | undefined
}) {
  const today = useToday()
  return (
    <ol
      ref={listRef}
      aria-label="Discussion"
      className="flex flex-col px-4 pt-1 pb-4"
    >
      {withDayBreaks(rows, today).map((row) => {
        if (row.kind === "day") {
          return <DayBreakRow key={row.key} label={row.label} />
        }
        const { entry } = row
        if (entry.kind === "message") {
          const { message } = entry
          return (
            <DiscussionMessage
              {...shared}
              key={entry.key}
              message={message}
              verb={entry.verb}
              home={threads.find(
                (item) => item.thread.id === message.thread_id
              )}
              onReply={() => onReply(message)}
            />
          )
        }
        if (entry.kind === "edits") {
          return (
            <PageEditsRow
              key={entry.key}
              changes={entry.changes}
              at={entry.at}
              onSelect={onSelectChange}
            />
          )
        }
        return (
          <ChangeRow
            key={entry.key}
            change={entry.change}
            onSelect={onSelectChange}
          />
        )
      })}
    </ol>
  )
}

function ResolvedToggle({
  count,
  shown,
  onToggle,
}: {
  count: number
  shown: boolean
  onToggle: () => void
}) {
  return (
    <div className="px-4 pb-4">
      <Button
        type="button"
        variant="ghost"
        size="sm"
        aria-expanded={shown}
        onClick={onToggle}
      >
        {shown ? (
          <ChevronDownIcon aria-hidden="true" />
        ) : (
          <ChevronRightIcon aria-hidden="true" />
        )}
        {count === 1 ? "1 resolved thread" : `${count} resolved threads`}
      </Button>
    </div>
  )
}

function LoadedFeed({
  emptyText,
  rows: { entries, shown, foldedCount, resolvedShown, toggleResolved },
  ...rowProps
}: Omit<ComponentProps<typeof FeedRows>, "rows"> & {
  emptyText: string
  rows: ReturnType<typeof useDiscussionRows>
}) {
  if (entries.length === 0) {
    return (
      <p className="px-4 py-3 text-13 text-muted-foreground">{emptyText}</p>
    )
  }
  return (
    <>
      {shown.length === 0 ? (
        <p className="px-4 py-3 text-13 text-muted-foreground">
          Every thread here is resolved.
        </p>
      ) : null}
      <FeedRows {...rowProps} rows={shown} />
      {foldedCount === 0 ? null : (
        <ResolvedToggle
          count={foldedCount}
          shown={resolvedShown}
          onToggle={toggleResolved}
        />
      )}
    </>
  )
}

export function DiscussionFeed({
  target,
  emptyText,
  changes,
  blocks,
  messageActions,
  readOnlyAction,
  focusedThreadId,
  openThreadId,
  place,
  onOpenThread,
  zone,
  composerRef,
  focus,
  draft,
  gate,
  notice,
  runningRequestId,
  about,
  onlyYou,
}: DiscussionFeedProps) {
  const { principal } = useRouteContext({ from: "/_authed" })
  const query = useThreads(target)
  const { threads, isPending, isError } = query
  const isLoaded = !isPending && !isError
  const subject = subjectOf(target)
  const onDashboard = subject?.kind === "dashboard"
  const { replying, setReplyingTo, messages, posting, canWrite } = useReplying(
    query,
    onDashboard ? focusedThreadId : undefined
  )
  const users = useMemo(
    () => threadParticipants(messages.map((message) => message.actor)),
    [messages]
  )
  const rows = useDiscussionRows({
    messages,
    threads,
    changes: changes?.entries,
    openBlockThreads: blocks?.thread !== undefined,
    focusedThreadId,
  })
  const { entries, shown } = rows
  const anchored = blocks?.items.find((block) => block.id === blocks.anchor)
  const anchor = anchored?.id ?? null
  const list = useRef<HTMLOListElement>(null)
  const stickRef = useStickToBottom(
    `${shown.length}:${shown.at(-1)?.key ?? ""}`,
    list,
    place,
    messages.findLast((message) => isOwnMessage(message.actor, principal.id))
      ?.id
  )
  const announcement = useNewMessageNotice(messages, isLoaded, principal.id)

  const gateInput = { ...ungated, ...gate, canComment: canWrite }
  const ask = useCommentAsk(subject, gateInput, commentThreadOf(posting))
  const model = useComposer({
    ask,
    subject,
    place: threadPlace(posting?.thread.id ?? null, posting?.thread),
    target: spotOf({
      isReplying: replying !== null,
      about: about?.target,
      anchor,
      onDashboard,
    }),
    gate: gateInput,
    users,
    replyToId: replying?.id,
    ...(draft === undefined ? {} : { draft }),
    runningRequestId,
    onSent: () => {
      setReplyingTo(null)
      if (replying === null) about?.onRemove()
    },
  })
  const { field } = model
  useLoadedRichField()
  useImperativeHandle<TextField | null, TextField | null>(
    composerRef,
    () => field.current
  )
  const disabledReason = disabledReasonOf(query, canWrite)
  useWantedFocus(field, focus, disabledReason === null)

  return (
    <div className="flex min-h-0 flex-1 flex-col">
      <ScrollPane ref={stickRef} className="flex-1">
        {!isLoaded ? (
          <UnreadFeed query={query} />
        ) : (
          <LoadedFeed
            emptyText={emptyText}
            rows={rows}
            listRef={list}
            threads={threads}
            shared={{
              messages,
              users,
              target,
              blocks,
              zone,
              focusedThreadId,
              openThreadId,
              onOpenThread,
              messageActions,
            }}
            onReply={setReplyingTo}
            onSelectChange={changes?.onSelect}
          />
        )}
      </ScrollPane>
      <ComposerDock inPane>
        {isLoaded && !canWrite && readOnlyAction !== undefined ? (
          <ReadOnlyNote notice={notice} action={readOnlyAction} />
        ) : (
          <FeedComposer
            model={model}
            replying={replying}
            onStopReplying={() => setReplyingTo(null)}
            about={about}
            anchored={anchored}
            blocks={onDashboard && replying !== null ? undefined : blocks}
            onlyYou={onlyYou}
            notice={notice}
            disabledReason={disabledReason}
            runShown={(runId) =>
              entries.some((entry) => showsRun(entry, runId))
            }
          />
        )}
      </ComposerDock>
      <p role="status" className="sr-only">
        {liveRegionText(announcement.text, announcement.count)}
      </p>
    </div>
  )
}

function DiscussionParticipants({ target }: { target: string }) {
  const { threads } = useThreads(target)
  const participants = useMemo(
    () =>
      threadParticipantsOf(
        threads.flatMap((entry) =>
          entry.messages.map((message) => message.actor)
        )
      ),
    [threads]
  )
  if (participants.length === 0) return null
  return (
    <AuthorStack marks={participants} label={participantsLabel(participants)} />
  )
}

export function Discussion({ className, ...feed }: DiscussionProps) {
  return (
    <aside
      aria-label="Discussion"
      className={cn(
        "flex min-h-0 flex-col rounded-card border border-border bg-card",
        className
      )}
    >
      <header className="flex items-center justify-between gap-2 px-4 py-2.5">
        <h2 className="text-13 font-semibold">Discussion</h2>
        <DiscussionParticipants target={feed.target} />
      </header>
      <DiscussionFeed {...feed} />
    </aside>
  )
}
