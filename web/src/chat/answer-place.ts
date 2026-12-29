import {
  threadPlace,
  type AgentGate,
  type Place,
} from "@/conversation/delivery"
import type { ObservebaseRequest } from "@/observebase/queries"

export type AnswerSubject = { kind: string; id: string | null } | undefined

export type AnswerPlace = {
  subject: AnswerSubject
  place: Place
  mayReply?: boolean
  canSave?: boolean
  gate?: AgentGate
  onRevised?: (next: ObservebaseRequest) => void
}

type SharedThread = {
  id: string
  target: { kind: string; id: string }
  agent: NonNullable<Parameters<typeof threadPlace>[1]>["agent"]
  agent_off: boolean
  allowed_actions: readonly string[]
}

export function placeInChat(
  chatId: string | null,
  threadId: string | undefined,
  subject: AnswerSubject
): AnswerPlace {
  return {
    subject,
    place: {
      kind: "chat",
      chatId,
      ...(threadId === undefined ? {} : { threadId }),
    },
  }
}

export function placeInSharedThread(thread: SharedThread): AnswerPlace {
  return {
    subject: thread.target,
    place: threadPlace(thread.id, thread),
    mayReply: thread.allowed_actions.includes("reply"),
  }
}

export function placeInRecord(subject?: AnswerSubject): AnswerPlace {
  return {
    subject,
    place: { kind: "chat", chatId: null },
    mayReply: false,
    canSave: false,
  }
}
