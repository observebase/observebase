import { useRef } from "react"
import { useQueryClient } from "@tanstack/react-query"
import { useRouteContext } from "@tanstack/react-router"

import { chatKeys } from "@/api/keys"
import { LoadProblem } from "@/components/load-problem"
import { ScrollPane } from "@/components/scroll-pane"
import { Button } from "@/components/ui/button"
import { Skeleton } from "@/components/ui/skeleton"
import { loadProblemText } from "@/api/errors"
import { couldNotLoad } from "@/lib/copy"
import type { FeedKeeper } from "@/lib/feed-place"
import { holdsChat, runningOwnTurnId } from "@/observebase/conversation"
import { SendQueuedNowButton } from "@/observebase/request-actions"

import { ChatMessageRow } from "./chat-message-row"
import { useChatMessages } from "./chat-messages"
import { useChatScroll } from "./chat-scroll"
import { chatWorks, useChat } from "./chats-queries"
import {
  ConversationComposer,
  chatSubject,
  type ComposerState,
  type ReuseText,
} from "./conversation"
import { JumpToLatest } from "./jump-to-latest"
import { QueuedTurnRow } from "./queued-row"
import { useOpenSent } from "./open-sent"
import { type ChatPanel } from "./panel-target"

type OpenChatData = NonNullable<ReturnType<typeof useChat>["data"]>

function composerState(open: OpenChatData): ComposerState {
  const latest = open.turns.at(-1)
  return {
    active: latest !== undefined && holdsChat(latest),
    replaying: false,
    afterFinding: false,
    scoped: open.chat.scope != null,
    queued: open.chat.queued_turn?.state === "waiting",
  }
}

export function PanelChat({
  chatId,
  chat,
  asks,
  panel,
  justStarted = false,
  inDashboard = false,
  openThreadId,
  place,
}: {
  chatId: string
  chat: OpenChatData
  asks: boolean
  panel: ChatPanel | null
  justStarted?: boolean
  inDashboard?: boolean
  openThreadId?: string | undefined
  place?: FeedKeeper | undefined
}) {
  const queryClient = useQueryClient()
  const { query, messages, readOnly } = useChatMessages(
    chatId,
    chatWorks(chat.chat)
  )
  const list = useRef<HTMLDivElement>(null)
  const target = query.data === undefined ? null : ""
  const { principal } = useRouteContext({ from: "/_authed" })
  const reuse = useRef<ReuseText | null>(null)
  const { pinToEnd, away } = useChatScroll(list, target, { place })
  const writes = !readOnly && asks
  const running = runningOwnTurnId(chat.turns, principal.id)
  const waiting = chat.chat.queued_turn
  const openSent = useOpenSent(() => {
    pinToEnd()
    void queryClient.invalidateQueries({ queryKey: chatKeys.messages(chatId) })
  })
  if (query.isError && query.data === undefined) {
    return (
      <LoadProblem
        title={couldNotLoad("this chat")}
        detail={loadProblemText(query.error)}
        retrying={query.isFetching}
        onRetry={() => void query.refetch()}
      />
    )
  }
  return (
    <>
      <ScrollPane className="flex-1">
        <div
          ref={list}
          role="region"
          aria-label="Conversation"
          tabIndex={-1}
          className="flex flex-col pb-4 outline-none"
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
            <Skeleton aria-busy="true" className="h-24 rounded-card" />
          ) : (
            messages.map((message) => (
              <ChatMessageRow
                key={message.id}
                chatId={chatId}
                message={message}
                highlighted={false}
                threadOpen={message.id === openThreadId}
                inDashboard={inDashboard}
                latest={message === messages.at(-1)}
                stoppedByComposer={writes ? running : undefined}
                onReuse={writes ? (text) => reuse.current?.(text) : undefined}
              />
            ))
          )}
          {!writes || waiting === null || waiting.thread_id !== null ? null : (
            <QueuedTurnRow
              chatId={chatId}
              queued={waiting}
              sendNow={
                running === undefined ? undefined : (
                  <SendQueuedNowButton requestId={running} />
                )
              }
            />
          )}
        </div>
      </ScrollPane>
      {!writes ? null : (
        <div className="relative flex-none pt-2 pb-1">
          <JumpToLatest shown={away} onJump={pinToEnd} />
          <ConversationComposer
            reuse={reuse}
            runningRequestId={running}
            chatId={chatId}
            subject={chatSubject(chat.chat)}
            dashboardTitle={undefined}
            panel={panel}
            state={composerState(chat)}
            size="line"
            autoFocus={justStarted}
            onSent={openSent}
          />
        </div>
      )}
    </>
  )
}
