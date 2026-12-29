import { useEffect, useRef } from "react"
import {
  useInfiniteQuery,
  useMutation,
  useQuery,
  useQueryClient,
} from "@tanstack/react-query"
import { toast } from "sonner"

import { api } from "@/api/client"
import { ApiError, problemText, unwrap } from "@/api/errors"
import { chatKeys } from "@/api/keys"
import type { components } from "@/api/schema.gen"
import { noCursor } from "@/lib/paging"
import { uniqueById } from "@/lib/unique-by-id"
import { useEveryPage } from "@/lib/use-every-page"
import {
  observebaseRequestQuery,
  type ObservebaseRequest,
} from "@/observebase/queries"

import {
  isWorking,
  oldestFirst,
  useChatMessages,
  useLoadUntil,
  usePollNewestPage,
  type ChatMessage,
} from "../chat-messages"
import { isMissing, useChat, type Chat } from "../chats-queries"
import { openerOf, threadOfLastRun, withThreadState } from "../started-threads"
import { useChatPollMs } from "../use-chat-events"
import {
  repliesBesideRunCard,
  replyRunStatus,
  runCardId,
  sharedRepliesBesideRunCard,
  threadWorking,
} from "./thread-model"

export type ThreadReply = components["schemas"]["Message"]

const sharedPollMs = 5000

const repliesPageSize = 50

function useSharedReplies(
  chatId: string,
  threadId: string,
  live: boolean,
  enabled: boolean
) {
  const query = useInfiniteQuery({
    queryKey: chatKeys.thread(chatId, threadId),
    enabled,
    initialPageParam: noCursor,
    queryFn: ({ pageParam, signal }) =>
      api
        .GET("/threads/{id}/messages", {
          params: {
            path: { id: threadId },
            query: pageParam === undefined ? {} : { cursor: pageParam },
          },
          signal,
        })
        .then(unwrap),
    getNextPageParam: (last) => last.next_cursor ?? undefined,
    retry: false,
    refetchInterval: ({ state }) =>
      live ||
      state.data?.pages.some((page) =>
        page.messages.some((message) => replyRunStatus(message) !== null)
      )
        ? sharedPollMs
        : false,
  })
  useEveryPage(query)
  return query
}

function usePrivateReplies(
  chatId: string,
  threadId: string,
  live: boolean,
  enabled: boolean
) {
  const queryKey = [...chatKeys.thread(chatId, threadId), "chat-messages"]
  const page = (cursor: string | undefined, signal: AbortSignal) =>
    api
      .GET("/chats/{id}/messages", {
        params: {
          path: { id: chatId },
          query: {
            thread_id: threadId,
            limit: repliesPageSize,
            ...(cursor === undefined ? {} : { cursor }),
          },
        },
        signal,
      })
      .then(unwrap)
  const query = useInfiniteQuery({
    queryKey,
    enabled,
    initialPageParam: noCursor,
    queryFn: ({ pageParam, signal }) => page(pageParam, signal),
    getNextPageParam: (last) => last.next_cursor ?? undefined,
    retry: false,
  })
  usePollNewestPage(
    queryKey,
    query.data,
    (signal) => page(noCursor, signal),
    (m) => isWorking(m.run?.state),
    live,
    useChatPollMs(chatId)
  )
  useLoadUntil(query, false)
  return query
}

export function repliesUnreadable(replies: {
  isError: boolean
  error: unknown
}): boolean {
  return (
    replies.isError &&
    !(replies.error instanceof ApiError && replies.error.status === 404)
  )
}

function useRun(id: string | null): ObservebaseRequest | undefined {
  return useQuery({
    ...observebaseRequestQuery(id ?? ""),
    enabled: id !== null,
    retry: false,
  }).data
}

function repliesOf(
  visibility: Chat["visibility"] | undefined,
  shared: ReturnType<typeof useSharedReplies>,
  own: ReturnType<typeof usePrivateReplies>
) {
  const { isError, error, isFetching, refetch } =
    visibility === "private" ? own : shared
  return {
    isLoaded:
      visibility === "private"
        ? !own.isPending
        : visibility === "shared" &&
          !shared.isPending &&
          (!shared.hasNextPage || shared.isFetchNextPageError),
    isError,
    error,
    isFetching,
    refetch: () => void refetch(),
  }
}

function useRefreshWhenDone(
  chatId: string,
  threadId: string,
  working: boolean
) {
  const queryClient = useQueryClient()
  const wasWorking = useRef(working)
  useEffect(() => {
    if (wasWorking.current && !working) {
      void queryClient.invalidateQueries({
        queryKey: chatKeys.thread(chatId, threadId),
      })
      void queryClient.invalidateQueries({
        queryKey: chatKeys.messages(chatId),
      })
    }
    wasWorking.current = working
  }, [working, queryClient, chatId, threadId])
}

function rootOf(messages: readonly ChatMessage[], threadId: string) {
  const listed = messages.find((message) => message.id === threadId)
  if (listed !== undefined) {
    return {
      root: { ...listed, thread: threadOfLastRun(listed) },
      opener: undefined,
    }
  }
  const opener = openerOf(messages, threadId)
  return { root: opener, opener }
}

export function useThread(chatId: string, threadId: string) {
  const messages = useChatMessages(chatId)
  const { root, opener } = rootOf(messages.messages, threadId)
  useLoadUntil(messages.query, root !== undefined)
  const runId = root?.thread?.digest?.run?.id ?? root?.run?.id ?? null
  const request = useRun(runId)
  const rootRequest = useRun(root?.run?.id ?? null)
  const working = threadWorking(request)
  const chat = useChat(chatId)
  const visibility =
    chat.data?.chat.visibility ?? (isMissing(chat.error) ? "shared" : undefined)
  const sharedReplies = useSharedReplies(
    chatId,
    threadId,
    working,
    visibility === "shared"
  )
  const privateReplies = usePrivateReplies(
    chatId,
    threadId,
    working,
    visibility === "private"
  )
  const replies = repliesOf(visibility, sharedReplies, privateReplies)
  useRefreshWhenDone(chatId, threadId, working)
  const cardId = runCardId(root, runId)
  const sharedPosted = uniqueById(
    sharedReplies.data?.pages,
    (page) => page.messages
  ).filter((message) => !message.is_root)
  const chatReplies = oldestFirst(privateReplies.data?.pages ?? [])
  const posted = sharedRepliesBesideRunCard(
    sharedPosted,
    request === undefined ? null : cardId
  )
  const { messages: chatPosted, total: chatPostedTotal } = repliesBesideRunCard(
    chatReplies,
    privateReplies.data?.pages[0]?.total_count ?? 0,
    cardId
  )
  const cardMessage =
    chatReplies.find((reply) => reply.run?.id === cardId) ??
    sharedPosted.find((reply) => reply.actor.run_id === cardId)
  return {
    query: messages.query,
    readOnly: messages.readOnly,
    queued: privateReplies.data?.pages[0]?.queued_turn ?? null,
    root:
      opener === undefined
        ? root
        : withThreadState(opener, {
            replies: chatPostedTotal,
            question: request?.question ?? null,
          }),
    runId,
    cardId,
    request,
    rootRequest,
    replies,
    posted,
    cardMessage: cardId === null ? undefined : cardMessage,
    chatPosted,
    chatPostedTotal,
    sharedThread: sharedReplies.data?.pages[0]?.threads[0],
    chat: chat.data?.chat,
    visibility,
  }
}

export type ThreadState = ReturnType<typeof useThread>

export function useSetThreadResolved(chatId: string, threadId: string) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (resolved: boolean) =>
      (resolved
        ? api.POST("/threads/{id}/resolve", {
            params: { path: { id: threadId } },
          })
        : api.POST("/threads/{id}/reopen", {
            params: { path: { id: threadId } },
          })
      ).then(unwrap),
    onError: (error) => toast.error(problemText(error)),
    onSettled: () =>
      queryClient.invalidateQueries({ queryKey: chatKeys.detail(chatId) }),
  })
}
