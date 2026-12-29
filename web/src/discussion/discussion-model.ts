import type { components } from "@/api/schema.gen"
import { mentionSegments } from "@/comments/mentions"
import type { Message, ThreadWithMessages } from "@/comments/thread-queries"
import { answerCoversBody } from "@/conversation/thread-state"
import { actorText } from "@/lib/author"
import { firstLine } from "@/runs/claims-model"
import { plainText } from "@/search/plain-text"

type Actor = components["schemas"]["Actor"]

export type BlockRef = { id: string; title: string }

export type DiscussionChange = {
  key: string
  at: string
  actor: Actor
  verb: string
  subject: { id: string; title: string } | null
  detail: string | null
  editsPage?: boolean
}

export type DiscussionEntry =
  | { kind: "message"; key: string; at: string; message: Message; verb: string }
  | { kind: "change"; key: string; at: string; change: DiscussionChange }

export type DiscussionRow =
  | DiscussionEntry
  | {
      kind: "edits"
      key: string
      at: string
      changes: [DiscussionChange, ...DiscussionChange[]]
    }

function byCreation(
  a: { created_at: string; id: string },
  b: { created_at: string; id: string }
): number {
  const gap = Date.parse(a.created_at) - Date.parse(b.created_at)
  return gap !== 0 ? gap : a.id.localeCompare(b.id)
}

type Posting = { thread: ThreadWithMessages | null; canWrite: boolean }

export type DiscussionModel = {
  messages: Message[]
  posting: Posting
}

export function threadAllowsReply(
  threads: readonly ThreadWithMessages[],
  threadId: string
): boolean {
  return threads.some(
    ({ thread }) =>
      thread.id === threadId && thread.allowed_actions.includes("reply")
  )
}

export function firstReplyLine(
  threads: readonly ThreadWithMessages[],
  threadId: string
): string | null {
  const reply = threads
    .find(({ thread }) => thread.id === threadId)
    ?.messages.find((message) => !message.is_root)
  if (reply === undefined) return null
  const answered = answerCoversBody(reply, reply.answer)
    ? firstLine(reply.answer?.finding.markdown ?? "")
    : ""
  return plainText(answered || reply.body)
}

function postingOf(
  threads: readonly ThreadWithMessages[],
  canComment: boolean,
  replyingTo: Pick<Message, "thread_id"> | null
): Posting {
  if (replyingTo !== null) {
    const quoted = threads.find(
      ({ thread }) =>
        thread.id === replyingTo.thread_id &&
        thread.allowed_actions.includes("reply")
    )
    if (quoted !== undefined) return { thread: quoted, canWrite: true }
  }
  return { thread: null, canWrite: canComment }
}

export function discussionModel(
  threads: readonly ThreadWithMessages[],
  canComment: boolean,
  replyingTo: Pick<Message, "thread_id"> | null
): DiscussionModel {
  return {
    messages: threads.flatMap((entry) => entry.messages).sort(byCreation),
    posting: postingOf(threads, canComment, replyingTo),
  }
}

export function staysOnItsBlock({
  thread,
  messages,
}: ThreadWithMessages): boolean {
  return (
    thread.block_id !== null &&
    !messages.some((message) => message.is_root && message.run != null)
  )
}

const commented = "commented"
const replied = "replied"
const askedAgent = "asked the agent"

export function plainFromTheBubble(verb: string): boolean {
  return [commented, replied, askedAgent].includes(verb)
}

export function messageVerb(message: Message): string {
  if (message.reply_to !== null) {
    return `replied to ${actorText(message.reply_to.actor)}`
  }
  if (!message.is_root) return replied
  if (!message.mentions.some((mention) => mention.kind !== "user")) {
    return commented
  }
  return message.run ? askedAgent : "mentioned the agent"
}

function byTime(a: DiscussionEntry, b: DiscussionEntry): number {
  const gap = Date.parse(a.at) - Date.parse(b.at)
  if (gap !== 0) return gap
  if (a.kind !== b.kind) return a.kind === "change" ? -1 : 1
  return a.key.localeCompare(b.key)
}

export function openingLine(markdown: string): string {
  return markdown.trim().split("\n", 1)[0] ?? ""
}

export function quotedText(excerpt: string): string {
  return mentionSegments(excerpt)
    .map((segment) =>
      segment.kind === "text" ? segment.text : `@${segment.name}`
    )
    .join("")
}

export function askedTitle(body: string): string {
  const line = openingLine(body)
  const words = mentionSegments(line)
    .map((segment) => (segment.kind === "text" ? segment.text : ""))
    .join("")
    .replace(/\s+/g, " ")
    .trim()
  return words === "" ? quotedText(line) : words
}

export function discussionEntries(
  messages: readonly Message[],
  changes: readonly DiscussionChange[]
): DiscussionEntry[] {
  const entries: DiscussionEntry[] = [
    ...messages.map((message): DiscussionEntry => ({
      kind: "message",
      key: `message:${message.id}`,
      at: message.created_at,
      message,
      verb: messageVerb(message),
    })),
    ...changes.map((change): DiscussionEntry => ({
      kind: "change",
      key: `change:${change.key}`,
      at: change.at,
      change,
    })),
  ]
  return entries.sort(byTime)
}

export function showsRun(entry: DiscussionEntry, runId: string): boolean {
  if (entry.kind !== "message") return false
  const { run, actor } = entry.message
  return run?.id === runId || actor.run_id === runId
}

function isOneRound(before: DiscussionChange, next: DiscussionChange): boolean {
  return (
    before.actor.kind === next.actor.kind &&
    before.actor.id === next.actor.id &&
    before.actor.acting_for?.id === next.actor.acting_for?.id &&
    new Date(before.at).toDateString() === new Date(next.at).toDateString()
  )
}

export function foldPageEdits(
  entries: readonly DiscussionEntry[]
): DiscussionRow[] {
  const rows: DiscussionRow[] = []
  for (const entry of entries) {
    if (entry.kind !== "change" || entry.change.editsPage !== true) {
      rows.push(entry)
      continue
    }
    const { change, key, at } = entry
    const last = rows.at(-1)
    if (last?.kind === "edits" && isOneRound(last.changes[0], change)) {
      last.changes.push(change)
      last.at = at
    } else rows.push({ kind: "edits", key, at, changes: [change] })
  }
  return rows
}
