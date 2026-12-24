import {
  useMutation,
  useQueryClient,
  type InfiniteData,
  type QueryKey,
} from "@tanstack/react-query"
import { useRouteContext } from "@tanstack/react-router"
import { toast } from "sonner"

import { api } from "@/api/client"
import { unwrap } from "@/api/errors"
import type { components } from "@/api/schema.gen"

export type Reaction = components["schemas"]["Reaction"]
type Actor = Reaction["actors"][number]

type ReactedPage = { messages: { id: string; reactions: Reaction[] }[] }
type ReactedCache = ReactedPage | InfiniteData<ReactedPage, string | undefined>

function pagesOf(data: ReactedCache): ReactedPage[] {
  return "pages" in data ? data.pages : [data]
}

function reactionsOf(data: ReactedCache | undefined, messageId: string) {
  if (data === undefined) return undefined
  for (const page of pagesOf(data)) {
    const found = page.messages.find((message) => message.id === messageId)
    if (found !== undefined) return found.reactions
  }
  return undefined
}

function withReactions(
  data: ReactedCache | undefined,
  messageId: string,
  reactions: Reaction[]
): ReactedCache | undefined {
  if (data === undefined) return data
  const page = (entry: ReactedPage): ReactedPage => ({
    ...entry,
    messages: entry.messages.map((message) =>
      message.id === messageId ? { ...message, reactions } : message
    ),
  })
  return "pages" in data ? { ...data, pages: data.pages.map(page) } : page(data)
}

function toggled(
  reactions: Reaction[],
  emoji: string,
  on: boolean,
  actor: Actor
): Reaction[] {
  const existing = reactions.find((entry) => entry.emoji === emoji)
  if (on) {
    if (existing === undefined) {
      return [...reactions, { emoji, count: 1, mine: true, actors: [actor] }]
    }
    if (existing.mine) return reactions
    return reactions.map((entry) =>
      entry === existing
        ? {
            ...entry,
            count: entry.count + 1,
            mine: true,
            actors: [...entry.actors, actor],
          }
        : entry
    )
  }
  if (existing === undefined || !existing.mine) return reactions
  if (existing.count <= 1)
    return reactions.filter((entry) => entry !== existing)
  return reactions.map((entry) =>
    entry === existing
      ? {
          ...entry,
          count: entry.count - 1,
          mine: false,
          actors: entry.actors.filter((who) => who.id !== actor.id),
        }
      : entry
  )
}

export function useReactToMessage(queryKey: QueryKey) {
  const queryClient = useQueryClient()
  const { principal } = useRouteContext({ from: "/_authed" })
  const mutationKey = [...queryKey, "react"]
  return useMutation({
    mutationKey,
    mutationFn: (input: { messageId: string; emoji: string; on: boolean }) => {
      const params = {
        params: {
          path: { id: input.messageId, emoji: input.emoji },
        },
      }
      return (
        input.on
          ? api.PUT("/messages/{id}/reactions/{emoji}", params)
          : api.DELETE("/messages/{id}/reactions/{emoji}", params)
      ).then(unwrap)
    },
    onMutate: async (input) => {
      await queryClient.cancelQueries({ queryKey })
      const before = queryClient.getQueryData<ReactedCache>(queryKey)
      const current = reactionsOf(before, input.messageId)
      if (current === undefined) return { before }
      const actor: Actor = {
        kind: principal.kind === "user" ? "user" : "agent",
        id: principal.id,
        name: principal.name,
      }
      queryClient.setQueryData<ReactedCache>(queryKey, (data) =>
        withReactions(
          data,
          input.messageId,
          toggled(current, input.emoji, input.on, actor)
        )
      )
      return { before }
    },
    onSuccess: async (body) => {
      await queryClient.cancelQueries({ queryKey })
      queryClient.setQueryData<ReactedCache>(queryKey, (data) =>
        withReactions(data, body.message_id, body.reactions)
      )
    },
    onError: (_error, _input, context) => {
      if (context?.before !== undefined) {
        queryClient.setQueryData(queryKey, context.before)
      }
      toast.error("Could not update the reaction")
    },
    onSettled: () =>
      queryClient.isMutating({ mutationKey }) <= 1
        ? queryClient.invalidateQueries({ queryKey })
        : undefined,
  })
}
