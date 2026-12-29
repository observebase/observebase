import { repliesText, digestMood, outcomeWord } from "../message-model"
import type { ChatMessage } from "../chat-messages"
import { waitingWords } from "@/question/question-model"

type ChatMessageThread = NonNullable<ChatMessage["thread"]>

export type ThreadLineState =
  "working" | "waiting" | "done" | "proposal" | "failed" | "idle"

const saidByTheCheck = new Set(["Finding", "Done"])

export function threadLineState(
  thread: Pick<ChatMessageThread, "digest" | "question">
): ThreadLineState {
  return thread.question === null ? digestMood(thread.digest) : "waiting"
}

export function threadLineWords(
  state: ThreadLineState,
  thread: Pick<
    ChatMessageThread,
    "digest" | "question" | "resolved_at" | "replies" | "last_reply_at"
  >,
  now: number
): string | null {
  switch (state) {
    case "working":
      return null
    case "waiting":
      return thread.question === null ? waitingWords(null) : "Waiting on you"
    case "failed":
      return outcomeWord(thread.digest)
    default:
  }
  if (thread.resolved_at !== null) return "Resolved"
  if (state === "idle") {
    return thread.replies === 0
      ? "No messages yet"
      : repliesText(thread.replies, thread.last_reply_at, now)
  }
  const word = outcomeWord(thread.digest)
  if (word !== null && !saidByTheCheck.has(word)) return word
  return state === "proposal" ? "Proposal ready" : null
}
