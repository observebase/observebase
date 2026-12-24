import { MessageSquareIcon } from "lucide-react"

import { repliesText } from "@/chat/message-model"
import { useNow } from "@/components/relative-time"
import type { Thread } from "@/comments/thread-queries"
import type { Actor } from "@/lib/author"

import { ThreadCard } from "./thread-card"

export function BlockThreadCard({
  thread,
  blockTitle,
  firstReply,
  participants,
  replies,
  lastReplyAt,
  onOpen,
  onHover,
}: {
  thread: Thread
  blockTitle: string
  firstReply: string | null
  participants: readonly Actor[]
  replies: number
  lastReplyAt: string | null
  onOpen: (threadId: string) => void
  onHover: (threadId: string | null) => void
}) {
  const now = useNow()
  return (
    <ThreadCard
      threadId={thread.id}
      openLabel={`Open the thread on ${blockTitle}`}
      icon={
        <MessageSquareIcon aria-hidden="true" className="size-3.5 flex-none" />
      }
      head={`${thread.status === "resolved" ? "Resolved thread" : "Thread"} on ${blockTitle}`}
      title={firstReply}
      participants={participants}
      footer={repliesText(replies, lastReplyAt, now)}
      onOpen={onOpen}
      onHover={onHover}
    />
  )
}
