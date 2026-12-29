import { firstLine } from "@/runs/claims-model"
import type { ThreadWithMessages } from "@/comments/thread-queries"
import { plainTitle } from "@/comments/plain-title"
import { plainText } from "@/search/plain-text"
import { threadDigest } from "@/discussion/thread-digest"

import type { ChatMessage } from "../chat-messages"
import { digestTitle, hasOwnTitle, outcomeWord } from "../message-model"
import {
  startedDigest,
  startedMood,
  startedTitle,
  threadOfLastRun,
  type StartedThread,
} from "../started-threads"
import { countsAsThread } from "./discussion-counts"
import { threadLineState, type ThreadLineState } from "./thread-line-state"

export type ListedThread = {
  id: string
  otherChatId: string | null
  title: string
  detail: string | null
  at: string
  state: ThreadLineState
  answerable: boolean
  resolved: boolean
  waitingRunId: string | null
  titleRunId: string | null
}

export type ThreadGroup = { label: string; threads: ListedThread[] }

const groupLabels = [
  "Waiting on you",
  "Working",
  "Conversations",
  "Done",
  "Resolved",
] as const

function groupOf(thread: ListedThread): (typeof groupLabels)[number] {
  if (thread.resolved) return "Resolved"
  switch (thread.state) {
    case "waiting":
      return thread.answerable ? "Waiting on you" : "Working"
    case "working":
      return "Working"
    case "idle":
      return "Conversations"
    case "done":
    case "proposal":
    case "failed":
      return "Done"
  }
}

export function groupThreads(threads: readonly ListedThread[]): ThreadGroup[] {
  const newestFirst = threads.toSorted(
    (a, b) => Date.parse(b.at) - Date.parse(a.at)
  )
  return groupLabels.flatMap((label) => {
    const inGroup = newestFirst.filter((thread) => groupOf(thread) === label)
    return inGroup.length === 0 ? [] : [{ label, threads: inGroup }]
  })
}

function fromStarted(
  thread: StartedThread,
  message: ChatMessage,
  otherChatId: string | null,
  answerable: boolean
): ListedThread {
  const state = startedMood(thread)
  return {
    id: thread.thread_id,
    otherChatId,
    title: startedTitle(thread),
    detail:
      state === "working"
        ? thread.step
        : state === "failed"
          ? outcomeWord(startedDigest(thread))
          : thread.result === null
            ? null
            : firstLine(thread.result),
    at: thread.finished_at ?? thread.started_at ?? message.created_at,
    state,
    answerable,
    resolved: thread.resolved_at !== null,
    waitingRunId: state === "waiting" ? thread.run_id : null,
    titleRunId: null,
  }
}

function fromMessage(
  message: ChatMessage,
  thread: NonNullable<ChatMessage["thread"]>,
  otherChatId: string | null,
  answerable: boolean
): ListedThread {
  const state = threadLineState(thread)
  const own = message.threads.find((each) => each.thread_id === message.id)
  const { digest } = thread
  return {
    id: message.id,
    otherChatId,
    title: digestTitle(message),
    detail:
      state === "waiting"
        ? (thread.question?.text ?? null)
        : state === "working"
          ? (own?.step ?? null)
          : state === "failed"
            ? outcomeWord(digest)
            : state === "proposal"
              ? "Proposal ready"
              : (digest?.answer?.first_line ?? null),
    at: thread.last_reply_at ?? message.created_at,
    state,
    answerable,
    resolved: thread.resolved_at !== null,
    waitingRunId:
      state === "waiting" && thread.question === null
        ? (digest?.run?.id ?? null)
        : null,
    titleRunId: hasOwnTitle(message) ? null : (message.run?.id ?? null),
  }
}

export function chatThreads(
  messages: readonly ChatMessage[],
  readOnly: boolean
): ListedThread[] {
  const listed = new Map<string, ListedThread>()
  for (const message of messages) {
    const { automated } = message
    if (automated?.result_hidden === true) continue
    const otherChatId = automated == null ? null : message.chat_id
    const ownThread = threadOfLastRun(message)
    if (ownThread !== null) {
      listed.set(
        message.id,
        fromMessage(message, ownThread, otherChatId, !readOnly)
      )
    }
    for (const thread of message.threads) {
      if (listed.has(thread.thread_id)) continue
      listed.set(
        thread.thread_id,
        fromStarted(thread, message, otherChatId, !readOnly)
      )
    }
  }
  return [...listed.values()]
}

export function threadsOfChat(threads: readonly ListedThread[]): number {
  return threads.filter(({ otherChatId }) => otherChatId === null).length
}

export function discussionThreads(
  threads: readonly ThreadWithMessages[]
): ListedThread[] {
  return threads.flatMap((entry) => {
    const { thread, messages } = entry
    const [first] = messages
    const last = messages.findLast((message) => !message.is_root)
    const digest = threadDigest(entry)
    if (first === undefined || !countsAsThread(entry)) return []
    const question = messages.find(
      (each) => each.question?.state === "open"
    )?.question
    return [
      {
        id: thread.id,
        otherChatId: null,
        title: digest?.title ?? plainText(plainTitle(first.body)),
        detail:
          question?.questions[0]?.question ??
          (last === undefined
            ? null
            : `${last.actor.label}: ${plainText(plainTitle(last.body))}`),
        at: (last ?? first).created_at,
        state: digest?.state ?? "idle",
        answerable: question?.can_answer === true,
        resolved: thread.status === "resolved",
        waitingRunId: null,
        titleRunId: null,
      },
    ]
  })
}
