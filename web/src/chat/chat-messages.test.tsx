import { QueryClientProvider } from "@tanstack/react-query"
import { act, renderHook, waitFor } from "@testing-library/react"
import type { ReactNode } from "react"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"

import type { ChatMessage } from "@/chat/chat-messages"
import { chatMessage, chatMessages } from "@/test/chat-messages"
import { testQueryClient } from "@/test/render"
import { fakeApi, type SentRequest } from "@/test/signed-in"

import { useChatMessages } from "./chat-messages"

const livePollMs = 5000

function wrapper() {
  const queryClient = testQueryClient()
  return ({ children }: { children: ReactNode }) => (
    <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
  )
}

function running(id: string) {
  return chatMessage({
    id,
    run: { id: `r-${id}`, kind: "investigate", state: "running" },
  })
}

function finished(id: string) {
  return chatMessage({
    id,
    run: { id: `r-${id}`, kind: "investigate", state: "succeeded" },
  })
}

function plain(id: string) {
  return chatMessage({ id })
}

type Pages = Record<string, { messages: ChatMessage[]; next: string | null }>

function serve(pages: () => Pages) {
  return fakeApi({
    "GET /chats/c1/messages": (request: SentRequest) => {
      const all = pages()
      const cursor = request.search.get("cursor")
      const page = all[cursor ?? "newest"]
      const total = Object.values(all).reduce(
        (sum, each) => sum + each.messages.length,
        0
      )
      return chatMessages(page?.messages ?? [], {
        next_cursor: page?.next ?? null,
        total_count: cursor === null ? total : null,
      })
    },
  })
}

async function loadThreePages() {
  const { result } = renderHook(() => useChatMessages("c1"), {
    wrapper: wrapper(),
  })
  await waitFor(() => expect(result.current.query.isSuccess).toBe(true))
  await act(() => result.current.query.fetchNextPage())
  await act(() => result.current.query.fetchNextPage())
  await waitFor(() => expect(result.current.query.data?.pages).toHaveLength(3))
  return result
}

async function oneInterval(result: Awaited<ReturnType<typeof loadThreePages>>) {
  await act(() => vi.advanceTimersByTimeAsync(livePollMs))
  await waitFor(() => expect(result.current.query.isFetching).toBe(false))
}

function ids(result: Awaited<ReturnType<typeof loadThreePages>>) {
  return result.current.messages.map((message) => message.id)
}

describe("useChatMessages", () => {
  beforeEach(() => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
  })
  afterEach(() => {
    vi.useRealTimers()
  })

  it("a live chat with several loaded pages polls once per interval", async () => {
    const api = serve(() => ({
      newest: { messages: [running("m3")], next: "p2" },
      p2: { messages: [plain("m2")], next: "p3" },
      p3: { messages: [plain("m1")], next: null },
    }))
    const result = await loadThreePages()
    const before = api.requests.length
    await oneInterval(result)
    const polled = api.requests.slice(before)
    expect(polled).toHaveLength(1)
    expect(polled[0]?.search.get("cursor")).toBeNull()
  })

  it("shows a message that arrives at the newest end after one poll", async () => {
    let arrived = false
    serve(() => ({
      newest: arrived
        ? { messages: [plain("m5"), running("m4")], next: "p2-later" }
        : { messages: [running("m4"), plain("m3")], next: "p2" },
      p2: { messages: [plain("m2")], next: "p3" },
      p3: { messages: [plain("m1")], next: null },
    }))
    const result = await loadThreePages()
    expect(ids(result)).toEqual(["m1", "m2", "m3", "m4"])
    expect(result.current.total).toBe(4)
    arrived = true
    await oneInterval(result)
    await waitFor(() =>
      expect(ids(result)).toEqual(["m1", "m2", "m3", "m4", "m5"])
    )
    expect(result.current.total).toBe(4)
  })

  it("stops polling once a live run on an older page ends", async () => {
    let ended = false
    const api = serve(() => ({
      newest: { messages: [plain("m3")], next: "p2" },
      p2: { messages: [plain("m2")], next: "p3" },
      p3: {
        messages: [ended ? finished("m1") : running("m1")],
        next: null,
      },
    }))
    const result = await loadThreePages()
    ended = true
    await oneInterval(result)
    await waitFor(() =>
      expect(result.current.messages[0]?.run?.state).toBe("succeeded")
    )
    const before = api.requests.length
    await oneInterval(result)
    expect(api.requests.slice(before)).toHaveLength(0)
  })

  it("polls nothing while no message is live", async () => {
    const api = serve(() => ({
      newest: { messages: [plain("m3")], next: "p2" },
      p2: { messages: [plain("m2")], next: "p3" },
      p3: { messages: [plain("m1")], next: null },
    }))
    const result = await loadThreePages()
    const before = api.requests.length
    await oneInterval(result)
    await oneInterval(result)
    expect(api.requests.slice(before)).toHaveLength(0)
  })
})
