import { useState } from "react"
import { Link } from "@tanstack/react-router"

import { EvidenceRail } from "@/runs/evidence-rail"
import { EmptyState } from "@/components/empty-state"
import { buttonVariants } from "@/components/ui/button"
import type { FeedKeeper } from "@/lib/feed-place"
import { useDocumentTitle } from "@/lib/document-title"
import { cn } from "@/lib/utils"

import { chatWorks, isMissing, useChat, useChatName } from "./chats-queries"
import { useChatMessages } from "./chat-messages"
import { ConversationBody } from "./conversation-body"
import { wasJustStarted } from "./open-sent"
import { RunPanel } from "./run-panel/run-panel"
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
  const [justStarted] = useState(() => wasJustStarted(chatId))
  const chat = useChat(chatId)
  const { query, messages } = useChatMessages(
    chatId,
    chatWorks(chat.data?.chat)
  )
  useFollowBuild(messages)
  const turns = (chat.data?.turns ?? []).map((summary) => ({
    id: summary.id,
    summary,
  }))
  const name = useChatName(chatId)
  useDocumentTitle(
    `${name.title ?? (name.missing ? "Chat not found" : "Chat")} - Observebase`
  )
  if (query.data === undefined && isMissing(query.error)) {
    return <ChatNotFound />
  }
  return (
    <EvidenceRail
      chatId={chat.data === undefined ? null : chatId}
      turns={turns}
      enabled={false}
    >
      <ConversationBody
        chatId={chatId}
        size="page"
        highlight={highlight}
        openThreadId={openThreadId}
        place={place}
        justStarted={justStarted}
        onOpenRun={openRun}
      />
      {run === undefined ? null : (
        <RunPanel key={run} chatId={chatId} runId={run} />
      )}
    </EvidenceRail>
  )
}
