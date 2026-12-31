import { useQuery } from "@tanstack/react-query"

import { repliesText } from "@/chat/message-model"
import { ThreadLine } from "@/chat/thread/thread-line"
import type { ThreadLineState } from "@/chat/thread/thread-line-state"
import { cardQuery } from "@/comments/thread-link-card"
import type { ThreadWithMessages } from "@/comments/thread-queries"
import { useNow } from "@/components/relative-time"
import { waitingWords } from "@/question/question-model"

import {
  firstReplyLine,
  repliesOutOfSight,
  staysOnItsBlock,
  type BlockRef,
} from "./discussion-model"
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
  onHover?: ((threadId: string | null) => void) | undefined
}

function lineWords(
  state: ThreadLineState,
  resolved: boolean,
  replies: string | null,
  messages: ThreadWithMessages["messages"]
): string | null {
  if (state === "waiting") {
    return waitingWords(
      messages.find(({ question }) => question?.state === "open")?.question
    )
  }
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
      words={lineWords(state, thread.status === "resolved", replies, messages)}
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

export function DashboardThreadLine(props: Props) {
  const card = useQuery(cardQuery("thread", props.entry.thread.id))
  const inChat = card.data?.links.some((link) => link.kind === "chat") === true
  return (
    <DiscussionThreadLine
      {...props}
      onOpen={inChat ? props.onOpen : undefined}
    />
  )
}

function WordsChip({ quote, onShow }: { quote: string; onShow: () => void }) {
  return (
    <button
      type="button"
      aria-label={`Show "${quote}" on the page`}
      onClick={onShow}
      className="flex max-w-full items-start gap-1.5 self-start rounded-chip border-l-2 border-status-warning bg-status-warning-container px-2 py-0.5 text-left text-xs text-foreground outline-none hover:underline focus-visible:ring-2 focus-visible:ring-ring"
    >
      <span className="line-clamp-2 min-w-0 wrap-anywhere">{quote}</span>
    </button>
  )
}

export function CommentThreadLine({
  entry,
  blocks,
  onShowWords,
  ...rest
}: Pick<Props, "entry" | "open" | "onOpen" | "onHover"> & {
  blocks: readonly BlockRef[]
  onShowWords: ((threadId: string) => void) | undefined
}) {
  const { id, block_id, anchor } = entry.thread
  const quote = anchor?.quote
  const block = blocks.find((each) => each.id === block_id)?.title ?? "a block"
  const standsForThread = staysOnItsBlock(entry)
  const messages = standsForThread ? entry.messages : repliesOutOfSight(entry)
  const reply = firstReplyLine([{ ...entry, messages }], id)
  const digest = threadDigest(entry)
  const works = digest?.state === "working" || digest?.state === "waiting"
  return (
    <>
      {quote === undefined || onShowWords === undefined ? null : (
        <WordsChip quote={quote} onShow={() => onShowWords(id)} />
      )}
      <DiscussionThreadLine
        {...rest}
        entry={entry}
        title={reply ?? `Thread on ${block}`}
        label={
          standsForThread
            ? `Open the thread on ${block}`
            : `Open thread: ${reply}`
        }
        state={
          digest !== null && (standsForThread || works) ? digest.state : "idle"
        }
        runId={digest?.runId ?? null}
      />
    </>
  )
}
