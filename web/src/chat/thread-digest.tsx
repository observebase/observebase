import { useQuery } from "@tanstack/react-query"
import {
  ChevronRightIcon,
  CircleCheckIcon,
  CircleXIcon,
  GitBranchIcon,
  MessageSquareIcon,
} from "lucide-react"

import { cn } from "@/lib/utils"
import { observebaseRequestQuery } from "@/observebase/queries"
import { useRunEvents } from "@/observebase/use-run-events"
import { useNow } from "@/components/relative-time"

import type { ChatMessage } from "./chat-messages"
import { MessageThreadLink } from "./message-thread-link"
import { ApplyProposal } from "./apply-proposal"
import { OpenSavedDashboard } from "./open-saved-dashboard"
import {
  digestMood,
  digestTitle,
  outcomeWord,
  repliesText,
  type DigestMood,
} from "./message-model"
import { liveLineText } from "./thread/thread-model"

function MoodMark({ mood }: { mood: DigestMood }) {
  switch (mood) {
    case "working":
      return (
        <span
          aria-hidden="true"
          className="size-2 flex-none rounded-full bg-primary motion-safe:animate-pulse"
        />
      )
    case "done":
      return (
        <CircleCheckIcon
          aria-hidden="true"
          className="size-[15px] flex-none text-status-ok"
        />
      )
    case "proposal":
      return (
        <GitBranchIcon
          aria-hidden="true"
          className="size-[15px] flex-none text-primary"
        />
      )
    case "failed":
      return (
        <CircleXIcon
          aria-hidden="true"
          className="size-[15px] flex-none text-status-critical"
        />
      )
    case "idle":
      return (
        <MessageSquareIcon
          aria-hidden="true"
          className="size-[15px] flex-none text-muted-foreground"
        />
      )
  }
}

export function ThreadDigestCard({
  chatId,
  message,
  active,
  customAgentId,
}: {
  chatId: string
  message: ChatMessage
  active: boolean
  customAgentId?: string | undefined
}) {
  const now = useNow()
  const thread = message.thread
  const runId = thread?.digest?.run?.id ?? message.run?.id ?? ""
  const request = useQuery({
    ...observebaseRequestQuery(runId),
    enabled: runId !== "",
    retry: false,
  }).data
  const rootRunId = message.run?.id ?? ""
  const rootRequest = useQuery({
    ...observebaseRequestQuery(rootRunId),
    enabled: rootRunId !== "",
    retry: false,
  }).data
  useRunEvents(request)
  if (thread === null) return null
  const digest = thread.digest
  const mood = digestMood(digest)
  const title = digestTitle(message, rootRequest)
  const working = mood === "working"
  const tail = [
    working
      ? request === undefined
        ? "Working"
        : liveLineText(request)
      : outcomeWord(digest),
    thread.resolved_at === null ? null : "Resolved",
    thread.replies === 0
      ? null
      : repliesText(thread.replies, thread.last_reply_at, now),
  ].filter((part) => part !== null)
  const proposalId = mood === "proposal" ? (request?.proposal_id ?? null) : null
  return (
    <div className="mt-1.5 flex flex-col items-start gap-1.5">
      <MessageThreadLink
        chatId={chatId}
        messageId={message.id}
        customAgentId={customAgentId}
        aria-label={`Open thread: ${title}`}
        className={cn(
          "group/digest -mx-2 flex min-h-8 max-w-full min-w-0 items-center gap-2 rounded-control px-2 text-13 outline-none hover:bg-muted focus-visible:ring-2 focus-visible:ring-ring",
          active && "bg-muted"
        )}
      >
        <MoodMark mood={mood} />
        <span className="min-w-0 truncate font-medium">{title}</span>
        <span
          className={cn(
            "max-w-[60%] truncate text-xs text-muted-foreground",
            !working && "flex-none"
          )}
        >
          {tail.join(" · ")}
        </span>
        <ChevronRightIcon
          aria-hidden="true"
          className="size-3.5 flex-none text-muted-foreground"
        />
      </MessageThreadLink>
      {proposalId === null && request === undefined ? null : (
        <div className="flex flex-wrap items-center gap-1.5 empty:hidden">
          {proposalId === null ? null : (
            <ApplyProposal proposalId={proposalId} />
          )}
          {request === undefined ? null : (
            <OpenSavedDashboard run={request} size="xs" />
          )}
        </div>
      )}
    </div>
  )
}
