import {
  useMutation,
  useQueryClient,
  type QueryClient,
} from "@tanstack/react-query"

import { api } from "@/api/client"
import { ApiError, unwrap } from "@/api/errors"
import { chatKeys } from "@/api/keys"
import type { components } from "@/api/schema.gen"
import { refInputOf } from "@/conversation/context-refs"

type Chat = components["schemas"]["Chat"]
export type QueuedTurn = components["schemas"]["QueuedTurn"]
type QueueTurnBody = components["schemas"]["QueueTurnInput"]
export type QueueTurnInput = Omit<QueueTurnBody, "thread_id">

export const queueEndedText =
  "The run already ended, so nothing was queued. Send again to ask now."
export const queueStartingText =
  "The queued follow-up is already starting, so it can no longer change."

type Queueable = Pick<QueueTurnInput, "prompt" | "kind" | "context">

export function joinQueued<T extends Queueable>(
  waiting: Pick<QueuedTurn, "prompt" | "kind" | "context" | "state"> | null,
  next: T
): T {
  if (waiting?.state !== "waiting") return next
  const refs = new Map(
    [...waiting.context.map(refInputOf), ...(next.context ?? [])].map(
      (ref) =>
        [
          ref.kind === "time_range" ? ref.kind : JSON.stringify(ref),
          ref,
        ] as const
    )
  )
  return {
    ...next,
    prompt: `${waiting.prompt}\n\n${next.prompt}`,
    kind:
      waiting.kind === "ask" || waiting.kind === "auto"
        ? next.kind
        : waiting.kind,
    ...(refs.size === 0 ? {} : { context: [...refs.values()] }),
  }
}

export function queuedTurnProblem(error: unknown): string | null {
  if (!(error instanceof ApiError) || error.status !== 409) return null
  if (error.code === "no_active_turn") return queueEndedText
  if (error.code === "queued_turn_starting") return queueStartingText
  return null
}

export function refreshQueuedChat(queryClient: QueryClient, chatId: string) {
  return queryClient.invalidateQueries({ queryKey: chatKeys.detail(chatId) })
}

function keepChat(queryClient: QueryClient, chat: Chat) {
  queryClient.setQueryData<{ chat: Chat }>(chatKeys.detail(chat.id), (old) =>
    old === undefined ? old : { ...old, chat }
  )
}

export function useQueueTurn() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: ({
      chatId,
      threadId,
      ...body
    }: QueueTurnInput & { chatId: string; threadId?: string }) =>
      api
        .PUT("/chats/{id}/queued-turn", {
          params: { path: { id: chatId } },
          body: {
            ...body,
            ...(threadId === undefined ? {} : { thread_id: threadId }),
          },
        })
        .then(unwrap),
    onSuccess: (chat) => keepChat(queryClient, chat),
    onSettled: (_data, _error, { chatId }) =>
      refreshQueuedChat(queryClient, chatId),
  })
}

export function useRemoveQueuedTurn(chatId: string, threadId: string | null) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: () =>
      api
        .DELETE("/chats/{id}/queued-turn", {
          params: {
            path: { id: chatId },
            ...(threadId === null ? {} : { query: { thread_id: threadId } }),
          },
        })
        .then(unwrap),
    onSuccess: () => {
      if (threadId !== null) {
        return queryClient.invalidateQueries({
          queryKey: chatKeys.messages(chatId),
        })
      }
      queryClient.setQueryData<{ chat: Chat }>(
        chatKeys.detail(chatId),
        (old) =>
          old === undefined
            ? old
            : { ...old, chat: { ...old.chat, queued_turn: null } }
      )
    },
    onSettled: () => refreshQueuedChat(queryClient, chatId),
  })
}

const kindWords = {
  auto: "Ask",
  ask: "Ask",
  investigate: "Investigate",
  revise: "Revise",
} as const

export function queuedView(queued: Pick<QueuedTurn, "kind" | "state">): {
  kind: (typeof kindWords)[QueuedTurn["kind"]]
  state: { word: string; tone: "none" | "running" }
  changes: boolean
} {
  const starting = queued.state === "starting"
  return {
    kind: kindWords[queued.kind],
    state: starting
      ? { word: "Starting", tone: "running" }
      : { word: "Queued", tone: "none" },
    changes: !starting,
  }
}
