import type { QueryClient } from "@tanstack/react-query"

import { ApiError } from "@/api/errors"
import {
  observebaseRequestQuery,
  type ObservebaseRequest,
} from "@/observebase/queries"

import { chatQuery } from "./chats-queries"

export type RunPlace =
  | { kind: "thread"; chatId: string; threadId: string }
  | { kind: "message"; chatId: string; messageId: string }
  | { kind: "chat"; chatId: string }
  | { kind: "agent"; customAgentId: string; threadId: string }
  | { kind: "none" }

export function placeOfRun(
  request: Pick<
    ObservebaseRequest,
    "chat_id" | "message_id" | "thread_id" | "shared_chat"
  >
): RunPlace {
  const chatId = request.chat_id
  if (chatId !== null) {
    if (request.thread_id !== null) {
      return { kind: "thread", chatId, threadId: request.thread_id }
    }
    if (request.message_id !== null) {
      return { kind: "message", chatId, messageId: request.message_id }
    }
    return { kind: "chat", chatId }
  }
  const shared = request.shared_chat
  if (shared === null) return { kind: "none" }
  if (shared.custom_agent_id !== null) {
    return {
      kind: "agent",
      customAgentId: shared.custom_agent_id,
      threadId: shared.thread_id,
    }
  }
  return { kind: "thread", chatId: shared.id, threadId: shared.thread_id }
}

async function chatOpens(
  queryClient: QueryClient,
  chatId: string
): Promise<boolean> {
  try {
    await queryClient.query(chatQuery(chatId))
    return true
  } catch (error) {
    if (error instanceof ApiError && error.status === 404) return false
    throw error
  }
}

export async function resolveRunPlace(
  queryClient: QueryClient,
  requestId: string
): Promise<RunPlace> {
  const request = await queryClient.query(observebaseRequestQuery(requestId))
  if (
    request.chat_id !== null &&
    !(await chatOpens(queryClient, request.chat_id))
  ) {
    return { kind: "none" }
  }
  return placeOfRun(request)
}
