import { wakeSummary } from "./wake-text"
import type { ObservebaseRequest } from "@/observebase/queries"
import type { components } from "@/api/schema.gen"
import { mentionSegments, type MentionSegment } from "@/comments/mentions"
import { plainTitle } from "@/comments/plain-title"
import { formatRunDuration, turnDurationMs } from "@/chat/turn-model"
import { wholeNameSpans } from "@/conversation/tokens"
import { plainText } from "@/search/plain-text"
import { formatShortRelative } from "@/lib/time"

import { isWorking, type ChatMessage } from "./chat-messages"

type ContextRef = components["schemas"]["ContextRef"]
type RunQuestion = components["schemas"]["RunQuestion"]
type Digest = components["schemas"]["ThreadDigest"]

const runKindWords: Record<string, string> = {
  investigate: "Investigation",
  revise: "Revise",
  ask: "Ask",
  search: "Search",
  build: "Build",
}

export function runKindWord(kind: string | undefined): string | null {
  if (kind === undefined) return null
  return runKindWords[kind] ?? null
}

export type DigestMood =
  "working" | "waiting" | "done" | "proposal" | "failed" | "idle"

export function digestMood(digest: Digest | null | undefined): DigestMood {
  const run = digest?.run
  if (run === undefined)
    return digest?.proposal === undefined ? "idle" : "proposal"
  switch (run.state) {
    case "queued":
    case "running":
    case "canceling":
      return "working"
    case "input_required":
      return "waiting"
    case "failed":
    case "canceled":
      return "failed"
    default:
      return run.result_kind === "proposal" || digest?.proposal !== undefined
        ? "proposal"
        : "done"
  }
}

export function outcomeWord(digest: Digest | null | undefined): string | null {
  const run = digest?.run
  if (run === undefined) return null
  switch (run.state) {
    case "failed":
      return "Failed"
    case "canceled":
      return "Stopped"
    case "succeeded":
      break
    default:
      return null
  }
  return digestMood(digest) === "proposal" ? "Proposal ready" : null
}

export function durationText(
  startedAt: string | null,
  finishedAt: string | null
): string | null {
  if (finishedAt === null) return null
  const ms = turnDurationMs(startedAt, finishedAt, 0)
  if (ms === null) return null
  const seconds = Math.round(ms / 1000)
  if (seconds < 60) return `${seconds} s`
  if (seconds < 3600) {
    const minutes = Math.floor(seconds / 60)
    const rest = seconds % 60
    return rest === 0 ? `${minutes} min` : `${minutes} min ${rest} s`
  }
  return formatRunDuration(ms)
}

export function repliesText(
  replies: number,
  lastReplyAt: string | null,
  now: number
): string {
  if (replies === 0) return "no replies"
  const noun = replies === 1 ? "reply" : "replies"
  return lastReplyAt === null
    ? `${replies} ${noun}`
    : `${replies} ${noun} · last ${formatShortRelative(lastReplyAt, now).toLowerCase()}`
}

export function hasOwnTitle(message: ChatMessage): boolean {
  const digest = message.thread?.digest
  return (
    messageKind(message) !== "answer" ||
    Boolean(digest?.title || digest?.answer?.title || digest?.proposal?.title)
  )
}

export function digestTitle(
  message: ChatMessage,
  request?: Pick<ObservebaseRequest, "finding">
): string {
  const digest = message.thread?.digest
  const named = message.threads.find(
    (thread) => thread.thread_id === message.id
  )?.title
  const found =
    messageKind(message) === "answer" ? request?.finding?.title : undefined
  return (
    digest?.title ||
    digest?.answer?.title ||
    digest?.proposal?.title ||
    found ||
    named ||
    rootTitle(message, digest?.root || message.body)
  )
}

function rootTitle(message: ChatMessage, text: string): string {
  return message.kind === "wake"
    ? wakeSummary(message.wake?.trigger_kind, text)
    : plainText(plainTitle(text))
}

type BodyPart =
  | { kind: "text"; text: string }
  | { kind: "ref"; ref: ContextRef; text: string }
  | { kind: "mention"; text: string }

function named(ref: ContextRef): boolean {
  return ref.kind !== "time_range" && ref.kind !== "query" && ref.name !== ""
}

type Mentioned = Extract<MentionSegment, { kind: "mention" }>

function mentionedRef(ref: ContextRef, mention: Mentioned): boolean {
  const kind = mention.ref.kind === "user" ? "user" : "agent"
  return ref.kind === kind && ref.id === mention.ref.id
}

export function bodyParts(
  body: string,
  context: readonly ContextRef[]
): { parts: BodyPart[]; unplaced: ContextRef[] } {
  const found: { at: number; end: number; part: BodyPart }[] = []
  const unplaced: ContextRef[] = []
  const mentioned = new Set<ContextRef>()
  let at = 0
  for (const segment of mentionSegments(body)) {
    const end =
      at + (segment.kind === "text" ? segment.text : segment.raw).length
    if (segment.kind === "mention") {
      const ref = context.find((each) => mentionedRef(each, segment))
      if (ref !== undefined) mentioned.add(ref)
      const name =
        ref === undefined || ref.name === "" ? segment.name : ref.name
      found.push({ at, end, part: { kind: "mention", text: `@${name}` } })
    }
    at = end
  }
  const longestFirst = context
    .filter((ref) => !mentioned.has(ref))
    .sort((a, b) => b.name.length - a.name.length)
  for (const ref of longestFirst) {
    if (!named(ref)) {
      unplaced.push(ref)
      continue
    }
    const [span] = wholeNameSpans(body, ref.name)
    if (
      span === undefined ||
      found.some((each) => span.start < each.end && span.end > each.at)
    ) {
      unplaced.push(ref)
      continue
    }
    found.push({
      at: span.start,
      end: span.end,
      part: { kind: "ref", ref, text: ref.name },
    })
  }
  found.sort((a, b) => a.at - b.at)
  const parts: BodyPart[] = []
  let cursor = 0
  for (const { at: from, end, part } of found) {
    if (from > cursor) {
      parts.push({ kind: "text", text: body.slice(cursor, from) })
    }
    parts.push(part)
    cursor = end
  }
  if (cursor < body.length) {
    parts.push({ kind: "text", text: body.slice(cursor) })
  }
  return { parts, unplaced }
}

type OwnerActor = Pick<
  components["schemas"]["Actor"],
  "kind" | "id" | "run_id" | "agent"
>

export function isOwnMessage(actor: OwnerActor, viewerId: string): boolean {
  return (
    actor.kind === "user" &&
    actor.id === viewerId &&
    actor.run_id === null &&
    actor.agent === null
  )
}

type MessageKind = "answer" | "message"

export function messageKind(message: ChatMessage): MessageKind {
  return message.kind === "run" && message.run !== null ? "answer" : "message"
}

export function awaitsAnswer(message: ChatMessage): boolean {
  return (
    messageKind(message) === "message" &&
    message.thread === null &&
    isWorking(message.run?.state)
  )
}

type AskedPlace = {
  id: string
  actor: { run_id: string | null }
  question?: RunQuestion | null | undefined
}

export function resumesAfter(
  messages: readonly AskedPlace[],
  runId: string
): string | null {
  const at = messages.findLastIndex(
    ({ question }) => question?.run_id === runId && question.state !== "open"
  )
  const asked = messages[at]
  if (asked === undefined) return null
  const typed = messages[at + 1]
  return asked.question?.reply != null &&
    typed !== undefined &&
    typed.actor.run_id === null
    ? typed.id
    : asked.id
}

export function liveRuns(
  messages: readonly ChatMessage[],
  shownElsewhere: string | null = null
): ReadonlyMap<string, string> {
  const places = new Map<string, string>()
  for (const message of messages) {
    const runId = message.run?.id
    if (
      runId === undefined ||
      runId === shownElsewhere ||
      !awaitsAnswer(message) ||
      message.threads.some((thread) => thread.thread_id === message.id) ||
      places.has(runId)
    ) {
      continue
    }
    places.set(runId, resumesAfter(messages, runId) ?? message.id)
  }
  return new Map([...places].map(([runId, messageId]) => [messageId, runId]))
}

const clock = new Intl.DateTimeFormat("en-GB", {
  hour: "2-digit",
  minute: "2-digit",
  hour12: false,
})

const dateAndClockParts = {
  month: "short",
  day: "numeric",
  hour: "2-digit",
  minute: "2-digit",
  hourCycle: "h23",
} as const

const dateAndClock = new Intl.DateTimeFormat("en-US", dateAndClockParts)

const dateYearAndClock = new Intl.DateTimeFormat("en-US", {
  ...dateAndClockParts,
  year: "numeric",
})

export function messageTime(iso: string, now = new Date()): string {
  const at = new Date(iso)
  if (Number.isNaN(at.getTime())) return ""
  const format =
    at.getFullYear() === now.getFullYear() ? dateAndClock : dateYearAndClock
  return format.format(at)
}

export function clockTime(iso: string): string {
  const at = new Date(iso)
  return Number.isNaN(at.getTime()) ? "" : clock.format(at)
}
