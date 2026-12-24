import type { ThreadWithMessages } from "@/comments/thread-queries"
import { shownAnswer } from "@/conversation/run-answer"
import { askedAgentName } from "@/conversation/thread-state"
import type { Actor } from "@/lib/author"

export type ThreadDigest = {
  threadId: string
  head: string
  title: string
  answered: boolean
  replies: number
  actors: Actor[]
}

function repliesCount(digest: ThreadDigest): string {
  return `${digest.replies} ${digest.replies === 1 ? "reply" : "replies"}`
}

const mostMarks = 5

function distinctActors(actors: readonly Actor[]): Actor[] {
  const seen = new Map<string, Actor>()
  for (const actor of actors) {
    const key = `${actor.kind}:${actor.id}`
    if (!seen.has(key)) seen.set(key, actor)
  }
  return [...seen.values()].slice(0, mostMarks)
}

export function repliesLine(digest: ThreadDigest): string {
  const only = digest.actors.length === 1 ? digest.actors[0] : null
  return only === null || only === undefined
    ? repliesCount(digest)
    : `${repliesCount(digest)} · ${only.label}`
}

export function threadDigest({
  thread,
  messages,
}: ThreadWithMessages): ThreadDigest | null {
  const root = messages.find((message) => message.is_root)
  if (root === undefined) return null
  const replies = messages.filter((message) => !message.is_root)
  const answered = replies.flatMap((message) => {
    const shown = shownAnswer(message, thread)
    return shown === null ? [] : [{ by: message.actor, shown }]
  })
  const answer = answered.at(-1)
  const asking = messages.find((message) => message.run != null)
  const agent =
    asking?.run == null ? answer?.by.label : askedAgentName(asking, asking.run)
  if (agent === undefined) return null
  const answerTitle = answer?.shown.finding.title ?? ""
  const head =
    answer === undefined ? "Ask in a thread" : "Ask in a thread · Answer"
  return {
    threadId: thread.id,
    head: thread.status === "resolved" ? `${head} · Resolved` : head,
    title: answerTitle === "" ? `Asked ${agent}` : answerTitle,
    answered: answer !== undefined,
    replies: replies.length,
    actors: distinctActors(replies.map((message) => message.actor)),
  }
}
