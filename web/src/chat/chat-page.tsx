import { useRef, useState } from "react"
import { useQueryClient } from "@tanstack/react-query"
import { Link, useRouteContext } from "@tanstack/react-router"

import { loadProblemText } from "@/api/errors"
import { chatKeys } from "@/api/keys"
import { useToday } from "@/activity/timeline-list"
import { withDayBreaks, withoutLoneToday } from "@/activity/day-label"
import { EvidenceRail } from "@/runs/evidence-rail"
import { ComposerDock } from "@/components/composer-dock"
import { LoadProblem } from "@/components/load-problem"
import { EmptyState } from "@/components/empty-state"
import { Button, buttonVariants } from "@/components/ui/button"
import { Skeleton } from "@/components/ui/skeleton"
import { couldNotLoad } from "@/lib/copy"
import type { FeedKeeper } from "@/lib/feed-place"
import { useDocumentTitle } from "@/lib/document-title"
import { cn } from "@/lib/utils"
import { holdsChat, runningOwnTurnId } from "@/observebase/conversation"
import { SendQueuedNowButton } from "@/observebase/request-actions"
import { privateChatText, runWords } from "@/observebase/run-words"

import { chatWorks, isMissing, useChat, useChatName } from "./chats-queries"
import { useChatScroll } from "./chat-scroll"
import { useChatMessages } from "./chat-messages"
import { ChatMessageRow } from "./chat-message-row"
import {
  ConversationComposer,
  chatSubject,
  type ComposerState,
  type ReuseText,
} from "./conversation"
import { JumpToLatest } from "./jump-to-latest"
import { useOpenSent } from "./open-sent"
import { QueuedTurnRow } from "./queued-row"
import { RunPanel } from "./run-panel/run-panel"
import { SharedChatComposer } from "./thread/thread-composer"
import { useOpenRun } from "./run-panel/use-open-run"
import { useFollowBuild } from "./use-follow-build"

function ChatNotFound() {
  return (
    <div className="flex min-h-full flex-col items-center justify-center">
      <EmptyState
        title="Chat not found"
        action={
          <Link
            to="/chats"
            className={cn(buttonVariants({ variant: "outline" }))}
          >
            Back to chats
          </Link>
        }
      >
        It does not exist, or you cannot see it.
      </EmptyState>
    </div>
  )
}

function MessagesSkeleton() {
  return (
    <div aria-busy="true" className="flex flex-col gap-4 pt-4">
      <Skeleton className="h-11 w-2/3" />
      <Skeleton className="h-32 w-full rounded-card" />
    </div>
  )
}

export function ChatPage({
  chatId,
  highlight,
  openThreadId,
  place,
  run,
}: {
  chatId: string
  highlight?: string | undefined
  openThreadId?: string | undefined
  place?: FeedKeeper | undefined
  run?: string | undefined
}) {
  const openRun = useOpenRun()
  const queryClient = useQueryClient()
  const chat = useChat(chatId)
  const queuedTurn = chat.data?.chat.queued_turn ?? null
  const { query, messages, readOnly } = useChatMessages(
    chatId,
    chatWorks(chat.data?.chat)
  )
  useFollowBuild(messages)
  const list = useRef<HTMLDivElement>(null)
  const today = useToday()
  const [target, setTarget] = useState<string | null>(null)
  if (query.data !== undefined && target === null) setTarget(highlight ?? "")
  const { principal } = useRouteContext({ from: "/_authed" })
  const reuse = useRef<ReuseText | null>(null)
  const { pinToEnd, away } = useChatScroll(list, target, { place })
  const running = runningOwnTurnId(chat.data?.turns ?? [], principal.id)
  const turns = (chat.data?.turns ?? []).map((summary) => ({
    id: summary.id,
    summary,
  }))
  const latest = chat.data?.turns.at(-1)
  const active = latest !== undefined && holdsChat(latest)
  const first = chat.data?.turns.at(0)
  const name = useChatName(chatId)
  useDocumentTitle(
    `${
      name.title ??
      (name.missing
        ? "Chat not found"
        : first === undefined
          ? "Chat"
          : (runWords(first) ?? privateChatText))
    } - Observebase`
  )
  const openSent = useOpenSent(() => {
    pinToEnd()
    void queryClient.invalidateQueries({ queryKey: chatKeys.messages(chatId) })
  })

  if (query.isError && query.data === undefined) {
    if (isMissing(query.error)) return <ChatNotFound />
    return (
      <div className="mx-auto w-full max-w-[820px]">
        <LoadProblem
          title={couldNotLoad("this chat")}
          detail={loadProblemText(query.error)}
          retrying={query.isFetching}
          onRetry={() => void query.refetch()}
        />
      </div>
    )
  }

  const state: ComposerState = {
    active,
    replaying: false,
    afterFinding: false,
    scoped: chat.data?.chat.scope != null,
    queued: queuedTurn?.state === "waiting",
  }
  const subject = chatSubject(chat.data?.chat)
  const rows = withoutLoneToday(
    withDayBreaks(
      messages.map((message) => ({
        key: message.id,
        at: message.created_at,
        message,
      })),
      today
    )
  )

  return (
    <EvidenceRail turns={turns} enabled={false}>
      <div className="flex min-h-full flex-col items-center">
        <div
          ref={list}
          role="region"
          aria-label="Conversation"
          tabIndex={-1}
          className="flex w-full max-w-[820px] flex-1 flex-col pt-2 pb-6 outline-none"
        >
          {query.hasNextPage ? (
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
          ) : null}
          {target === null ? (
            <MessagesSkeleton />
          ) : (
            rows.map((row) =>
              row.kind === "day" ? (
                <DayRow key={row.key} label={row.label} />
              ) : (
                <ChatMessageRow
                  key={row.entry.key}
                  chatId={chatId}
                  message={row.entry.message}
                  highlighted={row.entry.message.id === highlight}
                  threadOpen={row.entry.message.id === openThreadId}
                  latest={row.entry.message === messages.at(-1)}
                  stoppedByComposer={readOnly ? undefined : running}
                  onReuse={
                    readOnly ? undefined : (text) => reuse.current?.(text)
                  }
                  onOpenRun={openRun}
                />
              )
            )
          )}
          {readOnly ||
          queuedTurn === null ||
          queuedTurn.thread_id !== null ? null : (
            <QueuedTurnRow
              chatId={chatId}
              queued={queuedTurn}
              sendNow={
                running === undefined ? undefined : (
                  <SendQueuedNowButton requestId={running} />
                )
              }
            />
          )}
        </div>
        {readOnly ? null : (
          <ComposerDock>
            <JumpToLatest shown={away} onJump={pinToEnd} />
            {(chat.data?.chat.visibility ??
              (isMissing(chat.error) ? "shared" : "private")) === "shared" ? (
              <SharedChatComposer chatId={chatId} />
            ) : (
              <ConversationComposer
                reuse={reuse}
                runningRequestId={running}
                chatId={chatId}
                subject={subject}
                dashboardTitle={chat.data?.chat.dashboard_title ?? undefined}
                panel={null}
                state={state}
                onSent={openSent}
              />
            )}
          </ComposerDock>
        )}
      </div>
      {run === undefined ? null : (
        <RunPanel key={run} chatId={chatId} runId={run} />
      )}
    </EvidenceRail>
  )
}

export function DayRow({ label }: { label: string }) {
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
