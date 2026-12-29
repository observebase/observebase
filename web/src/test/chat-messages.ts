import { componentSchemas } from "@/api/schema.zod.gen"
import type { ChatMessage } from "@/chat/chat-messages"

import { fixture, type Partially } from "./api-fixtures"

export function chatMessage(patch: Partially<ChatMessage> = {}): ChatMessage {
  return fixture(componentSchemas.ChatMessage, {
    id: "m1",
    kind: "message",
    body: "Why is checkout slow?",
    actor: {
      kind: "user",
      id: "u1",
      name: "Ada",
      origin: "web",
      client: null,
      run_id: null,
      label: "Ada",
      acting_for: null,
      agent: null,
    },
    created_at: "2026-11-25T14:00:00Z",
    edited_at: null,
    context: [],
    run: null,
    thread: null,
    threads: [],
    result: null,
    reactions: [],
    ...patch,
  })
}

export function chatMessages(
  messages: ChatMessage[],
  patch: Partially<{
    chat_id: string
    read_only: boolean
    next_cursor: string | null
    total_count: number | null
  }> = {}
) {
  return fixture(componentSchemas.ChatMessages, {
    chat_id: "c1",
    read_only: false,
    messages,
    next_cursor: null,
    total_count: messages.length,
    ...patch,
  })
}
