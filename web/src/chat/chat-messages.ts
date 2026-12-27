import { useEffect } from "react"
import {
  infiniteQueryOptions,
  useInfiniteQuery,
  useQuery,
  useQueryClient,
  type InfiniteData,
  type QueryKey,
} from "@tanstack/react-query"

import { api } from "@/api/client"
import { unwrap } from "@/api/errors"
import { chatKeys } from "@/api/keys"
import type { components } from "@/api/schema.gen"
import { noCursor } from "@/lib/paging"
import { uniqueById } from "@/lib/unique-by-id"

import { chatQuery, isMissing } from "./chats-queries"
import { useChatEvents, useChatPollMs } from "./use-chat-events"

export type ChatMessage = components["schemas"]["ChatMessage"]
type ChatMessagesPage = components["schemas"]["ChatMessages"]

const pageSize = 50

const workingStates: ReadonlySet<string> = new Set([
  "queued",
  "running",
  "canceling",
  "input_required",
])

export function isWorking(state: string | undefined): boolean {
  return state !== undefined && workingStates.has(state)
}

function messageIsLive(message: ChatMessage): boolean {
  return (
    isWorking(message.run?.state) ||
    isWorking(message.thread?.digest?.run?.state) ||
    message.threads.some((thread) => isWorking(thread.state))
  )
}

function chatMessagesPage(
  chatId: string,
  cursor: string | undefined,
  signal?: AbortSignal
) {
  return api
    .GET("/chats/{id}/messages", {
      params: {
        path: { id: chatId },
        query: {
          limit: pageSize,
          ...(cursor === undefined ? {} : { cursor }),
        },
      },
      ...(signal === undefined ? {} : { signal }),
    })
    .then(unwrap)
}

export function chatMessagesQuery(chatId: string) {
  return infiniteQueryOptions({
    queryKey: chatKeys.messages(chatId),
    queryFn: ({ pageParam, signal }) =>
      chatMessagesPage(chatId, pageParam, signal),
    initialPageParam: noCursor,
    getNextPageParam: (last) => last.next_cursor ?? undefined,
    staleTime: 2_000,
  })
}

type MessagePages = InfiniteData<ChatMessagesPage>

function anyLive(
  pages: readonly ChatMessagesPage[],
  isLive: (message: ChatMessage) => boolean
): boolean {
  return pages.some((page) => page.messages.some(isLive))
}

function withNewestPage(
  cached: MessagePages,
  newest: ChatMessagesPage
): MessagePages | null {
  const [first, ...older] = cached.pages
  if (first === undefined) return null
  const firstParam = cached.pageParams[0]
  if (newest.next_cursor === null)
    return { pages: [newest], pageParams: [firstParam] }
  const oldestPolled = newest.messages.at(-1)?.id
  const overlap = first.messages.findIndex(
    (message) => message.id === oldestPolled
  )
  if (overlap === -1) return null
  return {
    pages: [
      {
        ...newest,
        messages: [...newest.messages, ...first.messages.slice(overlap + 1)],
        next_cursor: first.next_cursor,
      },
      ...older,
    ],
    pageParams: cached.pageParams,
  }
}

function olderPageStillLive(
  merged: MessagePages,
  newest: ChatMessagesPage,
  isLive: (message: ChatMessage) => boolean
): boolean {
  if (newest.messages.some(isLive)) return false
  const polled = new Set(newest.messages.map((message) => message.id))
  return merged.pages.some((page) =>
    page.messages.some((message) => !polled.has(message.id) && isLive(message))
  )
}

export function usePollNewestPage(
  queryKey: QueryKey,
  pages: MessagePages | undefined,
  fetchNewest: (signal: AbortSignal) => Promise<ChatMessagesPage>,
  isLive: (message: ChatMessage) => boolean,
  forceLive: boolean,
  pollMs: number
) {
  const queryClient = useQueryClient()
  const loaded = pages !== undefined && pages.pages.length > 0
  useQuery({
    queryKey: [...queryKey, "newest"],
    enabled: loaded && (forceLive || anyLive(pages.pages, isLive)),
    initialData: null,
    staleTime: Infinity,
    refetchInterval: pollMs,
    retry: false,
    queryFn: async ({ signal }) => {
      if (queryClient.isFetching({ queryKey, exact: true }) > 0) return null
      const newest = await fetchNewest(signal)
      const cached = queryClient.getQueryData<MessagePages>(queryKey)
      if (cached === undefined) return null
      const merged = withNewestPage(cached, newest)
      if (merged === null || olderPageStillLive(merged, newest, isLive)) {
        void queryClient.invalidateQueries({ queryKey, exact: true })
        return null
      }
      queryClient.setQueryData<MessagePages>(queryKey, merged)
      return null
    },
  })
}

export function oldestFirst(pages: readonly ChatMessagesPage[]): ChatMessage[] {
  return uniqueById(pages, (page) => page.messages).reverse()
}

export function useChatMessages(chatId: string, chatLive = false) {
  const query = useInfiniteQuery(chatMessagesQuery(chatId))
  const chat = useQuery({ ...chatQuery(chatId), enabled: false })
  useChatEvents(
    chatId,
    chat.data?.chat.visibility === "private" && !isMissing(chat.error)
  )
  usePollNewestPage(
    chatKeys.messages(chatId),
    query.data,
    (signal) => chatMessagesPage(chatId, noCursor, signal),
    messageIsLive,
    chatLive,
    useChatPollMs(chatId)
  )
  const messages = oldestFirst(query.data?.pages ?? [])
  return {
    query,
    messages,
    total: query.data?.pages[0]?.total_count ?? 0,
    readOnly: query.data?.pages[0]?.read_only ?? false,
  }
}

const findPages = 20

export function useLoadUntil(
  query: ReturnType<typeof useChatMessages>["query"],
  found: boolean
) {
  const { hasNextPage, isFetching, isFetchNextPageError } = query
  const fetched = query.data?.pages.length ?? 0
  const { fetchNextPage } = query
  useEffect(() => {
    if (found || fetched >= findPages) return
    if (hasNextPage && !isFetching && !isFetchNextPageError) {
      void fetchNextPage({ cancelRefetch: false })
    }
  }, [
    found,
    fetched,
    hasNextPage,
    isFetching,
    isFetchNextPageError,
    fetchNextPage,
  ])
}
