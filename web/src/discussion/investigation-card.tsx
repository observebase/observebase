import { useQuery } from "@tanstack/react-query"
import { CircleCheckIcon } from "lucide-react"

import { durationText, repliesText, runKindWord } from "@/chat/message-model"
import { useNow } from "@/components/relative-time"
import type { Actor } from "@/lib/author"
import { observebaseRequestQuery } from "@/observebase/queries"

import { ThreadCard } from "./thread-card"

export function InvestigationCard({
  threadId,
  runId,
  title,
  added,
  participants,
  replies,
  lastReplyAt,
  onOpen,
  onHover,
}: {
  threadId: string
  runId: string
  title: string
  added: boolean
  participants: readonly Actor[]
  replies: number
  lastReplyAt: string | null
  onOpen: (threadId: string) => void
  onHover: (threadId: string | null) => void
}) {
  const now = useNow()
  const request = useQuery({
    ...observebaseRequestQuery(runId),
    retry: false,
  }).data
  const head = [
    runKindWord(request?.kind) ?? "Investigation",
    "Finding",
    request === undefined
      ? null
      : durationText(request.started_at, request.finished_at),
  ].filter((part) => part !== null)
  const footer = [
    added ? "Added to the observation" : null,
    repliesText(replies, lastReplyAt, now),
  ].filter((part) => part !== null)
  return (
    <ThreadCard
      threadId={threadId}
      openLabel={`Open thread: ${title}`}
      icon={
        <CircleCheckIcon
          aria-hidden="true"
          className="size-[15px] flex-none text-status-ok"
        />
      }
      head={head.join(" · ")}
      title={title}
      participants={participants}
      footer={footer.join(" · ")}
      onOpen={onOpen}
      onHover={onHover}
    />
  )
}
