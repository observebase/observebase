import { useState } from "react"
import {
  queryOptions,
  useMutation,
  useQuery,
  useQueryClient,
} from "@tanstack/react-query"
import { toast } from "sonner"

import { api } from "@/api/client"
import { ApiError, problemText, unwrap } from "@/api/errors"
import { useServerOffers } from "@/api/me"
import { agentKeys, chatKeys } from "@/api/keys"
import { chatQuery } from "@/chat/chats-queries"
import type { components } from "@/api/schema.gen"

import {
  choosesResponder,
  observerResponder,
  refOf,
  refusalText,
  responderGroups,
  responderOf,
  subjectParam,
  type AgentListItem,
  type AgentRef,
  type Responder,
  type ResponderGroup,
} from "./responder"
import type { Place } from "./delivery"
import type { Subject } from "./send-plan"

type ChatResponder = components["schemas"]["ChatResponder"]

const responderPageSize = 250

function responderOptionsQuery(subject: string | undefined) {
  return queryOptions({
    queryKey: agentKeys.responders(subject ?? ""),
    queryFn: ({ signal }) =>
      api
        .GET("/agents", {
          params: {
            query: {
              purpose: "private_responder",
              limit: responderPageSize,
              ...(subject === undefined ? {} : { subject }),
            },
          },
          signal,
        })
        .then(unwrap),
    staleTime: 30_000,
    retry: false,
  })
}

function chatResponderQuery(chatId: string) {
  return queryOptions({
    queryKey: chatKeys.responder(chatId),
    queryFn: ({ signal }) =>
      api
        .GET("/chats/{id}/responder", {
          params: { path: { id: chatId } },
          signal,
        })
        .then(unwrap),
    staleTime: 30_000,
    retry: false,
  })
}

function useSetChatResponder(chatId: string) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (responder: AgentRef | null) =>
      api
        .PUT("/chats/{id}/responder", {
          params: { path: { id: chatId } },
          body: { responder },
        })
        .then(unwrap),
    onSuccess: (saved) =>
      queryClient.setQueryData(chatKeys.responder(chatId), saved),
    onError: (error) => {
      toast.error(
        refusalText(error) ??
          problemText(error, { fallback: "Could not change who answers." })
      )
      void queryClient.invalidateQueries({
        queryKey: chatKeys.responder(chatId),
      })
    },
  })
}

export type ResponderState = {
  active: boolean
  groups: ResponderGroup[]
  current: Responder | null
  choose: (agent: AgentListItem) => void
  pick: AgentRef | null
  resolving: boolean
  failed: boolean
  retry: () => void
  locked: boolean
  reset: () => void
}

const idle: ResponderState = {
  active: false,
  groups: [],
  current: null,
  choose: () => undefined,
  pick: null,
  resolving: false,
  failed: false,
  retry: () => undefined,
  locked: false,
  reset: () => undefined,
}

function chatIdOf(place: Place): string | null {
  if (place.kind === "chat") return place.chatId
  if (place.kind === "canvas" && place.tool === "ask") return place.chatId
  return null
}

function storedResponder(
  stored: ChatResponder["responder"] | undefined,
  agents: readonly AgentListItem[]
): Responder | null {
  if (stored === undefined || stored === null) return null
  const listed = agents.find((agent) => agent.id === stored.id)
  return listed === undefined
    ? { ...stored, ownerId: null }
    : responderOf(listed)
}

function useChatIsWithAgent(chatId: string | null): boolean {
  const { data } = useQuery({ ...chatQuery(chatId ?? ""), enabled: false })
  if (data === undefined) return false
  const { subject } = data.chat
  return subject.kind === "agent" && subject.id !== null
}

function defaultResponder(
  agents: readonly AgentListItem[],
  defaultId: string | null,
  builtinOn: boolean
): Responder | null {
  const listed = agents.find((agent) => agent.id === defaultId)
  if (listed !== undefined) return responderOf(listed)
  return builtinOn ? observerResponder : null
}

function useStoredResponder(chatId: string | null, active: boolean) {
  const query = useQuery({
    ...chatResponderQuery(chatId ?? ""),
    enabled: active && chatId !== null,
  })
  const missing = query.error instanceof ApiError && query.error.status === 404
  return {
    stored: query.data,
    resolving: query.isLoading,
    failed: query.isError && query.data === undefined && !missing,
    retry: () => void query.refetch(),
  }
}

export function useResponder(
  place: Place,
  subject: Subject | null,
  placeId: string
): ResponderState {
  const active = choosesResponder(place)
  const chatId = chatIdOf(place)
  const builtinOn = useServerOffers().builtin_agent
  const queryClient = useQueryClient()
  const withAgent = useChatIsWithAgent(chatId)
  const listed = useQuery({
    ...responderOptionsQuery(subjectParam(subject)),
    enabled: active && !withAgent,
  }).data
  const { stored, resolving, failed, retry } = useStoredResponder(
    chatId,
    active
  )
  const [local, setLocal] = useState<{
    key: string
    responder: Responder
  } | null>(null)
  const set = useSetChatResponder(chatId ?? "")
  if (!active) return idle
  const agents = listed?.agents ?? []
  const defaultId = listed?.default_agent_id ?? null
  const picked =
    chatId === null && local?.key === placeId ? local.responder : null
  const chosen =
    chatId === null ? picked : storedResponder(stored?.responder, agents)
  const locked = stored?.read_only === true || withAgent
  const current =
    resolving || failed
      ? null
      : (chosen ??
        (withAgent ? null : defaultResponder(agents, defaultId, builtinOn)))
  function choose(agent: AgentListItem) {
    if (locked) return
    const responder = responderOf(agent)
    if (chatId === null) {
      setLocal({ key: placeId, responder })
      return
    }
    queryClient.setQueryData<ChatResponder>(chatKeys.responder(chatId), {
      chat_id: chatId,
      read_only: false,
      responder: { kind: agent.kind, id: agent.id, name: agent.name },
    })
    set.mutate({ kind: agent.kind, id: agent.id })
  }
  return {
    active,
    groups: responderGroups(agents, defaultId),
    current,
    choose,
    pick: picked === null ? null : refOf(picked),
    resolving,
    failed,
    retry,
    locked,
    reset: () => setLocal(null),
  }
}
