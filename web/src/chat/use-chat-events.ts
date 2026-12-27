import { useEffect, useSyncExternalStore } from "react"
import {
  useQueryClient,
  type InvalidateQueryFilters,
  type QueryClient,
} from "@tanstack/react-query"
import * as z from "zod/mini"

import { chatKeys, observebaseKeys } from "@/api/keys"
import { readAgain } from "@/api/read-again"
import { parsePayload } from "@/lib/parse"
import { keepStreamOpen } from "@/live/kept-stream"
import { usePageStreamHeld } from "@/live/page-stream"
import { isUnfinishedRun } from "@/observebase/queries"

const pollMs = 5_000
const safetyPollMs = 30_000

const digestFrame = z.object({ thread_id: z.string().check(z.minLength(1)) })

type ChatStream = { readers: number; live: boolean; close: () => void }

const streams = new Map<string, ChatStream>()
const liveListeners = new Set<() => void>()

function subscribeToLive(notify: () => void) {
  liveListeners.add(notify)
  return () => liveListeners.delete(notify)
}

function connect(
  chatId: string,
  queryClient: QueryClient,
  reportLive: (live: boolean) => void
): () => void {
  const read = (filters: InvalidateQueryFilters) =>
    void readAgain(queryClient, filters)
  const readChat = () => {
    read({ queryKey: chatKeys.detail(chatId), exact: true })
    read({ queryKey: chatKeys.allTurns(chatId) })
  }
  const readEverything = () => read({ queryKey: chatKeys.detail(chatId) })

  return keepStreamOpen({
    path: `/chats/${encodeURIComponent(chatId)}/events`,
    onLive: reportLive,
    onCut: readChat,
    frames: {
      ready: readEverything,
      resync: readEverything,
      "chat.message": () => {
        readChat()
        read({ queryKey: chatKeys.messages(chatId) })
        read({
          queryKey: observebaseKeys.requests(),
          predicate: (query) => isUnfinishedRun(query.state.data),
        })
      },
      "thread.digest": (data) => {
        const frame = parsePayload(digestFrame, data, null)
        if (frame === null) return
        read({ queryKey: chatKeys.thread(chatId, frame.thread_id) })
        read({ queryKey: chatKeys.messages(chatId) })
      },
    },
  })
}

function openStream(chatId: string, queryClient: QueryClient): ChatStream {
  const stream: ChatStream = { readers: 0, live: false, close: () => undefined }
  streams.set(chatId, stream)
  stream.close = connect(chatId, queryClient, (live) => {
    if (stream.live === live) return
    stream.live = live
    for (const notify of liveListeners) notify()
  })
  return stream
}

export function useChatEvents(chatId: string, isPrivate: boolean) {
  const queryClient = useQueryClient()
  const pageStreamHeld = usePageStreamHeld()
  const mayStream = isPrivate && !pageStreamHeld
  useEffect(() => {
    if (!mayStream) return
    const stream = streams.get(chatId) ?? openStream(chatId, queryClient)
    stream.readers++
    return () => {
      stream.readers--
      if (stream.readers > 0) return
      streams.delete(chatId)
      stream.close()
    }
  }, [chatId, mayStream, queryClient])
}

export function useChatPollMs(chatId: string): number {
  const live = useSyncExternalStore(
    subscribeToLive,
    () => streams.get(chatId)?.live ?? false
  )
  return live ? safetyPollMs : pollMs
}
