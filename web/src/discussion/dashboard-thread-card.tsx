import { useQuery } from "@tanstack/react-query"
import { CircleCheckIcon, MessageSquareIcon } from "lucide-react"

import { cardQuery } from "@/comments/thread-link-card"

import { ThreadCard } from "./thread-card"
import { repliesLine, type ThreadDigest } from "./thread-digest"

export function DashboardThreadCard({
  digest,
  onOpen,
}: {
  digest: ThreadDigest
  onOpen: ((threadId: string) => void) | undefined
}) {
  const card = useQuery(cardQuery("thread", digest.threadId))
  const inChat = card.data?.links.some((link) => link.kind === "chat") === true
  return (
    <div className="mt-2 flex flex-col">
      <ThreadCard
        threadId={digest.threadId}
        openLabel={`Open thread: ${digest.title}`}
        icon={
          digest.answered ? (
            <CircleCheckIcon
              aria-hidden="true"
              className="size-[15px] flex-none text-status-ok"
            />
          ) : (
            <MessageSquareIcon
              aria-hidden="true"
              className="size-[15px] flex-none"
            />
          )
        }
        head={digest.head}
        title={digest.title}
        participants={digest.actors}
        footer={repliesLine(digest)}
        {...(inChat && onOpen !== undefined ? { onOpen } : {})}
      />
    </div>
  )
}
