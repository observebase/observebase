import { useQuery } from "@tanstack/react-query"

import { repliesText } from "@/chat/message-model"
import { ThreadLine } from "@/chat/thread/thread-line"
import type { ThreadLineState } from "@/chat/thread/thread-line-state"
import { cardQuery } from "@/comments/thread-link-card"
import type { ThreadWithMessages } from "@/comments/thread-queries"
import { useNow } from "@/components/relative-time"

import { firstReplyLine, type BlockRef } from "./discussion-model"
import { threadDigest } from "./thread-digest"

type Props = {
  entry: ThreadWithMessages
  title: string
  label: string
  state: ThreadLineState
  runId: string | null
  added?: boolean
  open: boolean
  onOpen: ((threadId: string) => void) | undefined
  onHover?: (threadId: string | null) => void
}

function lineWords(
  state: ThreadLineState,
  resolved: boolean,
  replies: string | null
): string | null {
  if (state === "waiting") return "Waiting on you"
  if (state === "failed") return "Failed"
  if (state === "working") return null
  if (resolved) return "Resolved"
  return state === "idle" ? replies : null
}

export function DiscussionThreadLine({
  entry: { thread, messages },
  title,
  label,
  state,
  runId,
  added = false,
  open,
  onOpen,
  onHover,
}: Props) {
  const now = useNow()
  const count = messages.length - 1
  const replies =
    count < 1
      ? null
      : repliesText(count, messages.at(-1)?.created_at ?? null, now)
  const note = [added ? "Added to the observation" : null, replies].filter(
    (part) => part !== null
  )
  return (
    <ThreadLine
      threadId={thread.id}
      title={title}
      label={label}
      state={state}
      words={lineWords(state, thread.status === "resolved", replies)}
      open={open}
      trigger={
        onOpen === undefined ? null : (
          <button
            type="button"
            onClick={() => onOpen(thread.id)}
            onPointerEnter={() => onHover?.(thread.id)}
            onPointerLeave={() => onHover?.(null)}
            onFocus={() => onHover?.(thread.id)}
            onBlur={() => onHover?.(null)}
          />
        )
      }
      runId={runId}
      note={note.length === 0 ? null : note.join(" · ")}
    />
  )
}

export function DashboardThreadLine(props: Omit<Props, "added" | "onHover">) {
  const card = useQuery(cardQuery("thread", props.entry.thread.id))
  const inChat = card.data?.links.some((link) => link.kind === "chat") === true
  return (
    <DiscussionThreadLine
      {...props}
      onOpen={inChat ? props.onOpen : undefined}
    />
  )
}

export function BlockThreadLine({
  entry,
  blocks,
  ...rest
}: Pick<Props, "entry" | "open" | "onOpen" | "onHover"> & {
  blocks: readonly BlockRef[]
}) {
  const title =
    blocks.find((block) => block.id === entry.thread.block_id)?.title ??
    "a block"
  const digest = threadDigest(entry)
  return (
    <DiscussionThreadLine
      {...rest}
      entry={entry}
      title={firstReplyLine([entry], entry.thread.id) ?? `Thread on ${title}`}
      label={`Open the thread on ${title}`}
      state={digest?.state ?? "idle"}
      runId={digest?.runId ?? null}
    />
  )
}
