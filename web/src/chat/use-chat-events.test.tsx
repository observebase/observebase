import { QueryClientProvider } from "@tanstack/react-query"
import { act, renderHook, waitFor } from "@testing-library/react"
import type { ReactNode } from "react"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { panelRequestLimiter } from "@/dashboards/limiter"
import { useDashboardEvents } from "@/dashboards/live/use-dashboard-events"
import { useLiveTail } from "@/logs/use-live-tail"
import { useObservebaseRequest } from "@/observebase/queries"
import { fixture } from "@/test/api-fixtures"
import { chatMessage, chatMessages } from "@/test/chat-messages"
import { FakeEventSource } from "@/test/fake-event-source"
import { must } from "@/test/must"
import { testQueryClient } from "@/test/render"
import { fakeApi, problem, type SentRequest } from "@/test/signed-in"
import { request, routes } from "@/test/thread-fixtures"

import {
  useChatMessages,
  useLoadUntil,
  type ChatMessage,
} from "./chat-messages"
import { refreshChat, useAllChatTurns, useChat } from "./chats-queries"
import { useThread } from "./thread/use-thread"

const queryClients: ReturnType<typeof testQueryClient>[] = []

function wrapper(queryClient = testQueryClient()) {
  queryClients.push(queryClient)
  return ({ children }: { children: ReactNode }) => (
    <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
  )
}

function question(state: "running" | "succeeded") {
  return chatMessage({
    id: "question",
    run: { id: "r1", kind: "investigate", state },
  })
}

const answer = chatMessage({
  id: "answer",
  created_at: "2026-11-25T14:05:00Z",
})

const working = [question("running")]
const answered = [answer, question("succeeded")]

function privateChat(title = "Checkout") {
  return fixture(componentSchemas.ChatDetail, {
    chat: {
      id: "c1",
      title,
      visibility: "private",
      queued_turn: null,
      last_turn: null,
    },
    turns: [],
  })
}

function serve(extra: Record<string, unknown> = {}) {
  const chat: { messages: ChatMessage[] } = { messages: working }
  const api = fakeApi({
    "GET /chats/c1": privateChat(),
    "GET /chats/c1/messages": () => chatMessages(chat.messages),
    ...extra,
  })
  return {
    chat,
    api,
    reads: () => api.sent("GET", "/chats/c1/messages").length,
  }
}

async function openChat() {
  const hook = renderHook(
    () => ({ chat: useChat("c1"), ...useChatMessages("c1") }),
    { wrapper: wrapper() }
  )
  await waitFor(() => expect(hook.result.current.query.isSuccess).toBe(true))
  await waitFor(() => expect(hook.result.current.chat.isPending).toBe(false))
  return {
    ...hook,
    ids: () => hook.result.current.messages.map((message) => message.id),
  }
}

async function openLiveChat() {
  const hook = await openChat()
  await streamOpens()
  emit("ready")
  await settled()
  return hook
}

function streamOpens() {
  return waitFor(() => expect(FakeEventSource.open()).toHaveLength(1))
}

function settled() {
  return waitFor(() =>
    expect(queryClients.map((client) => client.isFetching())).toEqual(
      queryClients.map(() => 0)
    )
  )
}

function emit(name: string, data: Record<string, unknown> = {}) {
  act(() =>
    must(FakeEventSource.open()[0]).emit(name, { chat_id: "c1", ...data })
  )
}

function fail(readyState: number) {
  const source = must(FakeEventSource.open()[0])
  act(() => {
    source.readyState = readyState
    source.onerror?.()
  })
}

function wait(ms: number) {
  return act(() => vi.advanceTimersByTimeAsync(ms))
}

function hide(hidden: boolean) {
  vi.spyOn(document, "hidden", "get").mockReturnValue(hidden)
  vi.spyOn(document, "visibilityState", "get").mockReturnValue(
    hidden ? "hidden" : "visible"
  )
  act(() => {
    document.dispatchEvent(new Event("visibilitychange"))
  })
}

function held() {
  let release: () => void = () => undefined
  const gate = new Promise<void>((resolve) => {
    release = resolve
  })
  return { gate, release: () => act(() => release()) }
}

beforeEach(() => {
  vi.useFakeTimers({ shouldAdvanceTime: true })
  queryClients.length = 0
})

afterEach(() => {
  vi.useRealTimers()
  vi.restoreAllMocks()
})

describe("a private chat", () => {
  it("shows an answer as soon as it is announced", async () => {
    const { chat, reads } = serve()
    const { ids } = await openLiveChat()
    expect(must(FakeEventSource.open()[0]).url).toBe("/api/v1/chats/c1/events")
    const before = reads()
    chat.messages = answered
    emit("chat.message", { message_id: "answer" })
    await waitFor(() => expect(ids()).toEqual(["question", "answer"]))
    expect(reads()).toBe(before + 1)
    await wait(120_000)
    expect(reads()).toBe(before + 1)
  })

  it("reads a run it shows as working again when its answer is announced", async () => {
    let status: "running" | "succeeded" = "running"
    const { chat, api } = serve({
      "GET /runs/r1": () => ({ request: request({ state: status, status }) }),
    })
    const { result } = renderHook(
      () => {
        useChat("c1")
        useChatMessages("c1")
        return useObservebaseRequest("r1")
      },
      { wrapper: wrapper() }
    )
    await waitFor(() => expect(result.current.data?.state).toBe("running"))
    await streamOpens()
    status = "succeeded"
    chat.messages = answered
    emit("chat.message", { message_id: "answer" })
    await wait(50)
    expect(result.current.data?.state).toBe("succeeded")
    const ended = api.sent("GET", "/runs/r1").length
    emit("chat.message", { message_id: "question" })
    await settled()
    expect(api.sent("GET", "/runs/r1")).toHaveLength(ended)
  })

  it("polls every 30 s while a run works, for a stream that died unnoticed", async () => {
    const { chat, reads } = serve()
    const { ids } = await openLiveChat()
    const before = reads()
    await wait(29_000)
    expect(reads()).toBe(before)
    chat.messages = answered
    await wait(2_000)
    await waitFor(() => expect(ids()).toEqual(["question", "answer"]))
  })

  it("reads a thread again on its digest", async () => {
    const api = fakeApi(routes(request()))
    const { result } = renderHook(() => useThread("c1", "m1"), {
      wrapper: wrapper(),
    })
    await waitFor(() => expect(result.current.replies.isLoaded).toBe(true))
    emit("ready")
    await settled()
    const replies = () =>
      api
        .sent("GET", "/chats/c1/messages")
        .filter((sent: SentRequest) => sent.search.get("thread_id") === "m1")
        .length
    const before = replies()
    emit("thread.digest", { thread_id: "m1" })
    await waitFor(() => expect(replies()).toBe(before + 1))
  })

  it("reads everything again after events it may have missed", async () => {
    const { chat } = serve()
    const { ids } = await openLiveChat()
    chat.messages = answered
    emit("resync")
    await waitFor(() => expect(ids()).toEqual(["question", "answer"]))
  })

  it("loses and repeats nothing over a dropped stream", async () => {
    const { chat } = serve()
    const { ids } = await openLiveChat()
    fail(FakeEventSource.CLOSED)
    chat.messages = answered
    await wait(1_100)
    expect(FakeEventSource.instances).toHaveLength(2)
    emit("ready")
    await waitFor(() => expect(ids()).toEqual(["question", "answer"]))
    emit("chat.message", { message_id: "answer" })
    await settled()
    expect(ids()).toEqual(["question", "answer"])
  })

  it("polls every 5 s while the browser reconnects the stream itself", async () => {
    const { reads } = serve()
    await openLiveChat()
    fail(FakeEventSource.CONNECTING)
    const before = reads()
    await wait(11_000)
    expect(reads()).toBe(before + 2)
    expect(FakeEventSource.instances).toHaveLength(1)
  })

  it("shows once the answer of a run that ended while the tab was hidden", async () => {
    const { chat, reads } = serve()
    const { ids } = await openLiveChat()
    hide(true)
    expect(FakeEventSource.open()).toHaveLength(0)
    const before = reads()
    chat.messages = answered
    await wait(60_000)
    expect(reads()).toBe(before)

    hide(false)
    await wait(1_000)
    emit("ready")
    await waitFor(() => expect(ids()).toEqual(["question", "answer"]))
    expect(FakeEventSource.instances).toHaveLength(2)
  })

  it("opens no stream in a tab that starts hidden until it is shown", async () => {
    hide(true)
    serve()
    await openChat()
    await wait(60_000)
    expect(FakeEventSource.instances).toHaveLength(0)
    hide(false)
    await wait(1_000)
    expect(FakeEventSource.open()).toHaveLength(1)
  })

  it("opens and reads nothing again while someone flips through tabs", async () => {
    const { reads } = serve()
    await openLiveChat()
    const before = reads()
    for (let flip = 0; flip < 5; flip++) {
      hide(true)
      await wait(300)
      hide(false)
      await wait(600)
    }
    hide(true)
    await wait(5_000)
    expect(FakeEventSource.instances).toHaveLength(1)
    expect(FakeEventSource.open()).toHaveLength(0)
    expect(reads()).toBe(before)
  })

  it("streams beside a dashboard only once the person leaves it", async () => {
    const { reads } = serve({
      "GET /dashboards/d1": problem(404, "not_found"),
    })
    const dashboard = renderHook(() => useDashboardEvents("d1", {}), {
      wrapper: ({ children }) => {
        const Providers = wrapper()
        return <Providers>{children}</Providers>
      },
    })
    await openChat()
    const before = reads()
    await wait(10_500)
    expect(FakeEventSource.open().map((source) => source.url)).toEqual([
      "/api/v1/dashboards/d1/events",
    ])
    expect(reads()).toBe(before + 2)
    dashboard.unmount()
    await wait(0)
    expect(FakeEventSource.open().map((source) => source.url)).toEqual([
      "/api/v1/chats/c1/events",
    ])
  })

  it("gives its stream up while a live tail runs beside it", async () => {
    serve()
    await openLiveChat()
    const tail = renderHook(() =>
      useLiveTail({
        uid: "loki",
        query: "{}",
        seed: [],
        running: true,
        session: 1,
        onFailed: () => undefined,
      })
    )
    expect(FakeEventSource.open()).toHaveLength(1)
    expect(must(FakeEventSource.open()[0]).url).toContain("tail")
    tail.unmount()
    await wait(0)
    expect(FakeEventSource.open().map((source) => source.url)).toEqual([
      "/api/v1/chats/c1/events",
    ])
  })

  it("holds a panel slot from open to close, also over a reopened stream", async () => {
    const release = vi.fn()
    const reserve = vi
      .spyOn(panelRequestLimiter, "reserve")
      .mockReturnValue(release)
    serve()
    const { unmount } = await openLiveChat()
    emit("closed", { reason: "lifetime" })
    expect(FakeEventSource.instances).toHaveLength(2)
    expect(reserve).toHaveBeenCalledOnce()
    expect(release).not.toHaveBeenCalled()
    unmount()
    expect(FakeEventSource.open()).toHaveLength(0)
    expect(release).toHaveBeenCalledOnce()
  })

  it("comes back after a delay when the server stops", async () => {
    serve()
    await openLiveChat()
    emit("closed", { reason: "stopping" })
    expect(FakeEventSource.open()).toHaveLength(0)
    await wait(1_100)
    expect(FakeEventSource.open()).toHaveLength(1)
  })

  it.each(["a refused stream", "a lost access"])(
    "opens no other stream after %s once the chat is gone",
    async (how) => {
      let gone = false
      serve({
        "GET /chats/c1": () =>
          gone ? problem(404, "not_found") : privateChat(),
      })
      await openLiveChat()
      gone = true
      if (how === "a refused stream") fail(FakeEventSource.CLOSED)
      else emit("closed", { reason: "access_lost" })
      await wait(120_000)
      expect(FakeEventSource.instances).toHaveLength(1)
    }
  )

  it("shares one stream between its views", async () => {
    serve()
    const first = await openChat()
    const second = await openChat()
    expect(FakeEventSource.instances).toHaveLength(1)
    first.unmount()
    expect(FakeEventSource.open()).toHaveLength(1)
    second.unmount()
    expect(FakeEventSource.open()).toHaveLength(0)
  })
})

describe("a chat with no stream", () => {
  it("polls a shared chat every 5 s while a run works", async () => {
    const { chat, reads } = serve({
      "GET /chats/c1": problem(404, "not_found"),
    })
    const { ids } = await openChat()
    const before = reads()
    await wait(10_500)
    expect(reads()).toBe(before + 2)
    chat.messages = answered
    await wait(5_000)
    await waitFor(() => expect(ids()).toEqual(["question", "answer"]))
    expect(FakeEventSource.instances).toHaveLength(0)
  })

  it("polls a shared thread every 5 s while its run works", async () => {
    const api = fakeApi(
      routes(request({ state: "running", status: "running" }), {
        "GET /chats/c1": problem(404, "not_found"),
        "GET /threads/m1/messages": fixture(componentSchemas.ThreadPage, {
          threads: [],
          messages: [],
        }),
      })
    )
    const { result } = renderHook(() => useThread("c1", "m1"), {
      wrapper: wrapper(),
    })
    await waitFor(() => expect(result.current.replies.isLoaded).toBe(true))
    const replies = () => api.sent("GET", "/threads/m1/messages").length
    const before = replies()
    await wait(10_500)
    expect(replies()).toBe(before + 2)
    expect(FakeEventSource.instances).toHaveLength(0)
  })
})

describe("an event during a read", () => {
  function threePages(gate: () => Promise<void> | undefined) {
    const { api } = serve({
      "GET /chats/c1/messages": async ({ search }: SentRequest) => {
        const cursor = search.get("cursor") ?? "p1"
        await gate()
        return chatMessages([chatMessage({ id: cursor })], {
          next_cursor: { p1: "p2", p2: "p3" }[cursor] ?? null,
          total_count: 3,
        })
      },
    })
    return (cursor: string | null) =>
      api
        .sent("GET", "/chats/c1/messages")
        .filter((sent) => sent.search.get("cursor") === cursor).length
  }

  it("keeps the older page someone asked for", async () => {
    const older = held()
    let holds = false
    const asked = threePages(() => (holds ? older.gate : undefined))
    const { result, ids } = await openLiveChat()
    holds = true
    act(() => void result.current.query.fetchNextPage())
    await waitFor(() => expect(asked("p2")).toBe(1))
    emit("chat.message", { message_id: "answer" })
    holds = false
    older.release()
    await settled()
    expect(ids()).toEqual(["p2", "p1"])
  })

  it("does not stall a walk to an older page that starts meanwhile", async () => {
    const newest = held()
    let holds = false
    const asked = threePages(() => (holds ? newest.gate : undefined))
    const { result, rerender } = renderHook(
      ({ target }: { target: string }) => {
        useChat("c1")
        const chat = useChatMessages("c1")
        const found = chat.messages.some((message) => message.id === target)
        useLoadUntil(chat.query, found)
        return found
      },
      { wrapper: wrapper(), initialProps: { target: "p1" } }
    )
    await streamOpens()
    emit("ready")
    await settled()
    const before = asked(null)
    holds = true
    emit("chat.message", { message_id: "answer" })
    await waitFor(() => expect(asked(null)).toBe(before + 1))
    rerender({ target: "p3" })
    holds = false
    newest.release()
    await waitFor(() => expect(result.current).toBe(true))
  })

  it("reads all the turns again when a message arrives", async () => {
    const { api } = serve({
      "GET /chats/c1": fixture(componentSchemas.ChatDetail, {
        chat: fixture(componentSchemas.Chat, {
          id: "c1",
          visibility: "private",
          turns: 1,
          last_turn: null,
          queued_turn: null,
        }),
        turns: [],
      }),
    })
    const wholeReads = () =>
      api.sent("GET", "/chats/c1").filter((sent) => !sent.search.has("limit"))
        .length
    renderHook(
      () => {
        useChatMessages("c1")
        return useAllChatTurns("c1")
      },
      { wrapper: wrapper() }
    )
    await streamOpens()
    emit("ready")
    await settled()
    const before = wholeReads()
    expect(before).toBeGreaterThan(0)
    emit("chat.message", { message_id: "answer" })
    await waitFor(() => expect(wholeReads()).toBe(before + 1))
  })

  it("reads again once a read that began before it lands", async () => {
    const slow = held()
    let title = "Before"
    let holds = false
    const { api } = serve({
      "GET /chats/c1": async () => {
        const read = privateChat(title)
        if (holds) await slow.gate
        return read
      },
    })
    const queryClient = testQueryClient()
    const { result } = renderHook(
      () => {
        useChatMessages("c1")
        return useChat("c1")
      },
      { wrapper: wrapper(queryClient) }
    )
    await streamOpens()
    emit("ready")
    await settled()
    const before = api.sent("GET", "/chats/c1").length
    holds = true
    const awaited = refreshChat(queryClient, "c1")
    await waitFor(() =>
      expect(api.sent("GET", "/chats/c1")).toHaveLength(before + 1)
    )
    title = "After"
    holds = false
    emit("chat.message", { message_id: "answer" })
    slow.release()
    await awaited
    await waitFor(() => expect(result.current.data?.chat.title).toBe("After"))
  })
})
