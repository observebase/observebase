import { useMutation, useQueryClient } from "@tanstack/react-query"

import { api } from "@/api/client"
import { unwrap } from "@/api/errors"
import { observebaseKeys } from "@/api/keys"
import type { components } from "@/api/schema.gen"

export type ChatPosted = components["schemas"]["ChatPosted"]

export type ChatTarget =
  | { chatId: string }
  | {
      subject: {
        kind: "home" | "dashboard" | "observation" | "proposal" | "agent"
        id?: string
      }
    }

type PostInput = {
  target: ChatTarget
  threadId: string | undefined
  body: string
  kind: "auto" | "ask" | "investigate"
  clientId: string
  timeZone: string | undefined
  context: components["schemas"]["ContextRefInput"][] | undefined
}

export function usePostChatMessage() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: async ({
      target,
      threadId,
      body,
      kind,
      clientId,
      timeZone,
      context,
    }: PostInput) => {
      const chatId =
        "chatId" in target
          ? target.chatId
          : (
              await api
                .POST("/chats", { body: { subject: target.subject } })
                .then(unwrap)
            ).id
      return api
        .POST("/chats/{id}/messages", {
          params: { path: { id: chatId } },
          body: {
            body,
            kind,
            ...(threadId === undefined ? {} : { thread_id: threadId }),
            client_id: clientId,
            ...(timeZone === undefined ? {} : { time_zone: timeZone }),
            ...(context === undefined || context.length === 0
              ? {}
              : { context }),
          },
        })
        .then(unwrap)
    },
    onSettled: () =>
      queryClient.invalidateQueries({ queryKey: observebaseKeys.mineAll() }),
  })
}
