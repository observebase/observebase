import { useMemo } from "react"
import {
  infiniteQueryOptions,
  queryOptions,
  useInfiniteQuery,
  useMutation,
  useQuery,
  useQueryClient,
  type QueryClient,
} from "@tanstack/react-query"

import { api } from "@/api/client"
import { ApiError, unwrap } from "@/api/errors"
import {
  chatKeys,
  objectKeys,
  observebaseKeys,
  type ChatsFilters,
  type ObjectCardKind,
} from "@/api/keys"
import type { components } from "@/api/schema.gen"
import { isOneOf } from "@/lib/parse"

import { useChatPollMs } from "./use-chat-events"

export type Chat = components["schemas"]["Chat"]

const activePollMs = 5000

function isLive(state: Chat["last_turn"]): boolean {
  return (
    state !== null &&
    (state.state === "queued" ||
      state.state === "running" ||
      state.state === "canceling" ||
      state.state === "input_required")
  )
}

export function isMissing(error: unknown): boolean {
  return error instanceof ApiError && error.status === 404
}

export function chatWorks(chat: Chat | undefined): boolean {
  return (
    chat !== undefined && (isLive(chat.last_turn) || chat.queued_turn !== null)
  )
}

const noChats: Chat[] = []

type ChatsPage = components["schemas"]["ChatList"]

function fetchChats(
  filters: ChatsFilters,
  limit: number,
  offset: number,
  signal: AbortSignal
): Promise<ChatsPage> {
  return api
    .GET("/chats", {
      params: {
        query: {
          ...(filters.q === undefined ? {} : { q: filters.q }),
          ...(filters.dashboardId === undefined
            ? {}
            : { dashboard_id: filters.dashboardId }),
          ...(filters.subject === undefined
            ? {}
            : { subject: filters.subject }),
          ...(filters.visibility === undefined
            ? {}
            : { visibility: filters.visibility }),
          ...(filters.scope === undefined ? {} : { scope: filters.scope }),
          ...(filters.archived === undefined ? {} : { archived: true }),
          ...(filters.startedAtHome === undefined
            ? {}
            : { started_at_home: true }),
          limit,
          offset,
        },
      },
      signal,
    })
    .then(unwrap)
}

function pollWhileLive(chats: readonly Chat[] | undefined): number | false {
  return chats?.some((chat) => isLive(chat.last_turn)) ? activePollMs : false
}

function chatsQuery(filters: ChatsFilters, page: number, pageSize: number) {
  return queryOptions({
    queryKey: chatKeys.list(filters, page, pageSize),
    queryFn: ({ signal }) =>
      fetchChats(filters, pageSize, (page - 1) * pageSize, signal),
    placeholderData: (previous, previousQuery) =>
      previousQuery?.queryKey[2].dashboardId === filters.dashboardId
        ? previous
        : undefined,
    staleTime: 10_000,
    refetchInterval: (query) => pollWhileLive(query.state.data?.chats),
  })
}

function listed(pages: readonly ChatsPage[]): number {
  return pages.reduce((count, page) => count + page.chats.length, 0)
}

function chatFeedQuery(filters: ChatsFilters, pageSize: number) {
  return infiniteQueryOptions({
    queryKey: chatKeys.feed(filters),
    queryFn: ({ pageParam, signal }) =>
      fetchChats(filters, pageSize, pageParam, signal),
    initialPageParam: 0,
    getNextPageParam: (last, pages) =>
      last.chats.length > 0 && listed(pages) < last.total_count
        ? listed(pages)
        : undefined,
    staleTime: 10_000,
    refetchInterval: (query) =>
      pollWhileLive(query.state.data?.pages.flatMap((page) => page.chats)),
  })
}

export function useChatFeed(filters: ChatsFilters, pageSize: number) {
  const query = useInfiniteQuery(chatFeedQuery(filters, pageSize))
  const byId = new Map(
    query.data?.pages.flatMap((page) =>
      page.chats.map((chat) => [chat.id, chat] as const)
    )
  )
  return { chats: [...byId.values()], query }
}

export function useChats(filters: ChatsFilters, pageSize = 20, page = 1) {
  const query = useQuery(chatsQuery(filters, page, pageSize))
  return { chats: query.data?.chats ?? noChats, query }
}

const recentTurns = 50

export function chatQuery(id: string) {
  return queryOptions({
    queryKey: chatKeys.detail(id),
    queryFn: ({ signal }) =>
      api
        .GET("/chats/{id}", {
          params: { path: { id }, query: { limit: recentTurns } },
          signal,
        })
        .then(unwrap),
    staleTime: 2_000,
  })
}

function allTurnsQuery(id: string) {
  return queryOptions({
    queryKey: chatKeys.allTurns(id),
    queryFn: ({ signal }) =>
      api.GET("/chats/{id}", { params: { path: { id } }, signal }).then(unwrap),
    staleTime: 2_000,
  })
}

export async function refreshChat(
  queryClient: QueryClient,
  id: string
): Promise<void> {
  await queryClient.query({ ...chatQuery(id), staleTime: 0 })
}

export function useChat(id: string | undefined) {
  const pollMs = useChatPollMs(id ?? "")
  return useQuery({
    ...chatQuery(id ?? ""),
    enabled: id !== undefined,
    refetchInterval: (query) =>
      chatWorks(query.state.data?.chat) ? pollMs : false,
  })
}

export function useAllChatTurns(id: string | undefined) {
  const pollMs = useChatPollMs(id ?? "")
  const chat = useChat(id)
  const recent = chat.data
  const missesOlder =
    recent !== undefined && recent.turns.length < recent.chat.turns
  const all = useQuery({
    ...allTurnsQuery(id ?? ""),
    enabled: missesOlder,
    refetchInterval: (query) =>
      chatWorks(query.state.data?.chat) ? pollMs : false,
  })
  const older = missesOlder ? all.data?.turns : undefined
  const turns = useMemo(() => {
    const byId = new Map(older?.map((turn) => [turn.id, turn]))
    for (const turn of recent?.turns ?? []) byId.set(turn.id, turn)
    return [...byId.values()]
  }, [older, recent])
  return {
    chat,
    turns,
    ready: recent !== undefined && (!missesOlder || !all.isPending),
    olderFailed: missesOlder && all.isError && all.data === undefined,
    older: all,
  }
}

const cardStaleMs = 60_000

function cardQuery(kind: ObjectCardKind, id: string) {
  return queryOptions({
    queryKey: objectKeys.card(kind, id),
    queryFn: ({ signal }) =>
      api
        .GET("/objects/{kind}/card", {
          params: { path: { kind }, query: { id } },
          signal,
        })
        .then(unwrap),
    staleTime: cardStaleMs,
    retry: false,
  })
}

const chatSubjectKinds = [
  "dashboard",
  "observation",
  "proposal",
  "custom_agent",
] as const

export type ChatSubject = {
  kind: (typeof chatSubjectKinds)[number]
  id: string
}

function useChatCard(id: string) {
  const detail = useChat(id)
  const card = useQuery({
    ...cardQuery("chat", id),
    enabled: isMissing(detail.error),
  })
  const link = card.data?.links.find((each) =>
    isOneOf(chatSubjectKinds, each.kind)
  )
  const subject =
    link !== undefined && isOneOf(chatSubjectKinds, link.kind)
      ? { kind: link.kind, id: link.id }
      : undefined
  return { detail, card, subject }
}

export function useSharedChatSubject(id: string): ChatSubject | undefined {
  return useChatCard(id).subject
}

export function useChatName(id: string): {
  title: string | undefined
  missing: boolean
} {
  const { detail, card, subject } = useChatCard(id)
  const subjectCard = useQuery({
    ...cardQuery(subject?.kind ?? "dashboard", subject?.id ?? ""),
    enabled: subject !== undefined,
  })
  return {
    title:
      detail.data?.chat.title ?? (subjectCard.data?.title || card.data?.title),
    missing: isMissing(card.error),
  }
}

export function useArchiveChat(id: string) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: () =>
      api
        .POST("/chats/{id}/archive", { params: { path: { id } } })
        .then(unwrap),
    onSettled: () =>
      Promise.all([
        queryClient.invalidateQueries({ queryKey: observebaseKeys.mineAll() }),
        queryClient.invalidateQueries({
          queryKey: observebaseKeys.request(id),
        }),
      ]),
  })
}

export function useUnarchiveChat(id: string) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: () =>
      api
        .PUT("/chats/{id}/state", {
          params: { path: { id } },
          body: { archived: false },
        })
        .then(unwrap),
    onSettled: () =>
      queryClient.invalidateQueries({ queryKey: observebaseKeys.mineAll() }),
  })
}
