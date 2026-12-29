import { plainTitle } from "@/comments/plain-title"
import { plainText } from "@/search/plain-text"

import { isWorking, type ChatMessage } from "./chat-messages"
import { digestMood, messageKind, type DigestMood } from "./message-model"

export type StartedThread = ChatMessage["threads"][number]

const noThreads: readonly StartedThread[] = []

export function startedTitle(
  thread: Pick<StartedThread, "title" | "request">
): string {
  return plainText(plainTitle(thread.title || thread.request))
}

export function startedDigest(thread: StartedThread) {
  return {
    v: 1,
    root: startedTitle(thread),
    run: { id: thread.run_id, state: thread.state, result_kind: "" },
  }
}

export function startedMood(thread: StartedThread): DigestMood {
  return digestMood(startedDigest(thread))
}

export function threadOfLastRun(message: ChatMessage): ChatMessage["thread"] {
  const { thread } = message
  const last = message.threads.find(
    (started) => started.thread_id === message.id
  )
  if (
    thread === null ||
    last === undefined ||
    last.run_id === thread.digest?.run?.id
  ) {
    return thread
  }
  return {
    ...thread,
    digest: {
      ...(thread.digest ?? startedDigest(last)),
      run: startedDigest(last).run,
    },
  }
}

function answers(
  message: ChatMessage,
  question: ChatMessage,
  threads: readonly StartedThread[]
): boolean {
  const runId = message.run?.id
  return (
    runId !== undefined &&
    messageKind(message) === "answer" &&
    message.question == null &&
    (runId === question.run?.id ||
      threads.some((thread) => thread.parent_id === runId))
  )
}

export function agentReplyOf(
  messages: readonly ChatMessage[],
  message: ChatMessage
): {
  openedMessage: ChatMessage | undefined
  hasAgentReply: boolean
  hasPostedResult: boolean
} {
  const threadId = message.opens_thread ?? message.id
  return {
    openedMessage: messages.find(({ id }) => id === message.opens_thread),
    hasAgentReply: messages.some((each) => each.opens_thread === message.id),
    hasPostedResult: messages.some(
      ({ result }) => result?.thread_id === threadId
    ),
  }
}

export function threadsByMessage(
  messages: readonly ChatMessage[]
): ReadonlyMap<string, readonly StartedThread[]> {
  const shown = new Map<string, readonly StartedThread[]>()
  const add = (messageId: string, threads: readonly StartedThread[]) => {
    if (threads.length === 0) return
    shown.set(messageId, [...(shown.get(messageId) ?? noThreads), ...threads])
  }
  const openerIds = new Map<string, string>()
  for (const { id, opens_thread } of messages) {
    if (opens_thread != null && !openerIds.has(opens_thread)) {
      openerIds.set(opens_thread, id)
    }
  }
  for (const message of messages) {
    const started = message.threads.filter(
      (thread) => thread.thread_id !== message.id
    )
    if (message.thread === null) {
      add(
        openerIds.get(message.id) ?? message.id,
        message.threads.filter((thread) => thread.thread_id === message.id)
      )
    }
    const answer = messages.find((each) => answers(each, message, started))
    if (answer === undefined && isWorking(message.run?.state)) continue
    add(answer?.id ?? message.id, started)
  }
  return shown
}

export function threadTitles(
  messages: readonly ChatMessage[]
): ReadonlyMap<string, string> {
  return new Map(
    messages.flatMap((message) => [
      ...message.threads.map(
        (thread) => [thread.thread_id, startedTitle(thread)] as const
      ),
      ...(message.result === null
        ? []
        : [[message.result.thread_id, message.result.title] as const]),
    ])
  )
}

const stoppableStates = new Set(["queued", "running", "input_required"])

export function startersToStop(threads: readonly StartedThread[]): {
  runIds: string[]
  threads: number
} {
  const stoppable = threads.flatMap(({ parent_id, state }) =>
    parent_id !== null && stoppableStates.has(state) ? [parent_id] : []
  )
  return { runIds: [...new Set(stoppable)], threads: stoppable.length }
}

const observer: ChatMessage["actor"] = {
  kind: "agent",
  id: "",
  name: "Observer",
  origin: null,
  client: null,
  run_id: null,
  label: "Observer",
  acting_for: null,
  agent: { kind: "builtin", name: "Observer", client: null },
}

export function openerOf(
  messages: readonly ChatMessage[],
  threadId: string
): ChatMessage | undefined {
  for (const message of messages) {
    const thread = message.threads.find((each) => each.thread_id === threadId)
    if (thread === undefined) continue
    const answer = messages.find((each) =>
      answers(each, message, message.threads)
    )
    return {
      ...message,
      id: thread.thread_id,
      kind: "message",
      body: thread.request,
      actor: answer?.actor ?? observer,
      created_at: thread.started_at ?? message.created_at,
      edited_at: null,
      context: [],
      run: null,
      threads: [],
      reactions: [],
      question: null,
      thread: {
        replies: 0,
        last_reply_at: null,
        resolved_at: thread.resolved_at,
        digest: startedDigest(thread),
        queued_turn: null,
        question: null,
      },
    }
  }
  return undefined
}

export function withThreadState(
  opener: ChatMessage,
  {
    replies,
    question,
  }: {
    replies: number
    question: ChatMessage["question"]
  }
): ChatMessage {
  if (opener.thread === null) return opener
  const waits = question?.state === "open" && question.can_answer
  return {
    ...opener,
    thread: {
      ...opener.thread,
      replies,
      question: waits
        ? {
            agent: { kind: "builtin", id: "", name: opener.actor.label },
            text: question.questions[0]?.question ?? "",
          }
        : null,
    },
  }
}
