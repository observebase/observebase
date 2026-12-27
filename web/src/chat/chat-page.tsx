import { Link } from "@tanstack/react-router"

import { EvidenceRail } from "@/runs/evidence-rail"
import { EmptyState } from "@/components/empty-state"
import { buttonVariants } from "@/components/ui/button"
import type { FeedKeeper } from "@/lib/feed-place"
import { useDocumentTitle } from "@/lib/document-title"
import { cn } from "@/lib/utils"
import { privateChatText, runWords } from "@/observebase/run-words"

import { chatWorks, isMissing, useChat, useChatName } from "./chats-queries"
import { useChatMessages } from "./chat-messages"
import { ConversationBody } from "./conversation-body"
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
  if (query.data === undefined && isMissing(query.error)) {
    return <ChatNotFound />
  }
  return (
    <EvidenceRail turns={turns} enabled={false}>
      <ConversationBody
        chatId={chatId}
        size="page"
        highlight={highlight}
        openThreadId={openThreadId}
        place={place}
        onOpenRun={openRun}
      />
      {run === undefined ? null : (
        <RunPanel key={run} chatId={chatId} runId={run} />
      )}
    </EvidenceRail>
  )
}
