import { QueryClientProvider } from "@tanstack/react-query"
import { act, renderHook, waitFor } from "@testing-library/react"
import type { ReactNode } from "react"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"

import { useChatEvents } from "@/chat/use-chat-events"
import { panelRequestLimiter } from "@/dashboards/limiter"
import { holdPageStream } from "@/live/page-stream"
import type { Partially } from "@/test/api-fixtures"
import { FakeEventSource } from "@/test/fake-event-source"
import { must } from "@/test/must"
import { testQueryClient } from "@/test/render"
import { fakeApi } from "@/test/signed-in"
import { request } from "@/test/thread-fixtures"

import { useObservebaseRequest, type ObservebaseRequest } from "./queries"
import { useRunEvents } from "./use-run-events"

function wrapper() {
  const queryClient = testQueryClient()
  return ({ children }: { children: ReactNode }) => (
    <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
  )
}

function working(patch: Partially<ObservebaseRequest> = {}) {
  return request({
    state: "running",
    status: "running",
    live_text: "Hello",
    ...patch,
  })
}

function serve(first = working()) {
  const server = { run: first }
  const api = fakeApi({
    "GET /runs/r1": () => ({ request: server.run }),
    "GET /runs/r2": () => ({ request: { ...server.run, id: "r2" } }),
  })
  return {
    server,
    reads: (id = "r1") => api.sent("GET", `/runs/${id}`).length,
  }
}

function useShownRun(id: string) {
  const { data } = useObservebaseRequest(id)
  useRunEvents(data)
  return data
}

async function openRun() {
  const hook = renderHook(() => useShownRun("r1"), { wrapper: wrapper() })
  await waitFor(() => expect(hook.result.current).toBeDefined())
  return hook
}

const readyData = {
  run_id: "r1",
  state: "running",
  claim_epoch: 1,
  text: "Hello",
  end: 5,
}

async function openLiveRun() {
  const hook = await openRun()
  await waitFor(() => expect(openPaths()).toEqual(["runs/r1"]))
  emit("ready", readyData)
  await wait(50)
  return hook
}

function openPaths() {
  return FakeEventSource.open().map((source) =>
    source.url.replace(/^\/api\/v1\/(.*)\/events$/, "$1")
  )
}

function emit(name: string, data: Record<string, unknown> = {}) {
  act(() => must(FakeEventSource.open()[0]).emit(name, data))
}

function delta(start: number, text: string, epoch = 1) {
  emit("run.text", {
    run_id: "r1",
    claim_epoch: epoch,
    start,
    end: start + text.length,
    text,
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

beforeEach(() => {
  vi.useFakeTimers({ shouldAdvanceTime: true })
})

afterEach(() => {
  vi.useRealTimers()
  vi.restoreAllMocks()
})

describe("a working run's stream", () => {
  it("shows the text as it is written without reading the run", async () => {
    const { reads } = serve()
    const { result } = await openLiveRun()
    const before = reads()
    delta(5, " there")
    await waitFor(() => expect(result.current?.live_text).toBe("Hello there"))
    delta(11, "x".repeat(2_000))
    await waitFor(() =>
      expect(result.current?.live_text).toBe("x".repeat(2_000))
    )
    expect(reads()).toBe(before)
  })

  it("keeps the newer text when an older read lands", async () => {
    const { reads } = serve()
    const { result } = await openLiveRun()
    delta(5, " there")
    const before = reads()
    emit("run.changed", { run_id: "r1", state: "running", claim_epoch: 1 })
    await waitFor(() => expect(reads()).toBe(before + 1))
    await wait(50)
    await waitFor(() => expect(result.current?.live_text).toBe("Hello there"))
  })

  it("starts anew with a new attempt", async () => {
    const { server } = serve()
    const { result } = await openLiveRun()
    server.run = working({ live_text: "" })
    emit("run.changed", { run_id: "r1", state: "running", claim_epoch: 2 })
    await waitFor(() => expect(result.current?.live_text).toBe(""))
    delta(0, "Again", 2)
    await waitFor(() => expect(result.current?.live_text).toBe("Again"))
  })

  it("reads the run when a piece does not follow what it has", async () => {
    const { server, reads } = serve()
    const { result } = await openLiveRun()
    const before = reads()
    server.run = working({ live_text: "Hello, all of it" })
    delta(9, "of it")
    await waitFor(() =>
      expect(result.current?.live_text).toBe("Hello, all of it")
    )
    expect(reads()).toBe(before + 1)
    emit("resync", { ...readyData, text: "Hello, all of it", end: 16 })
    delta(16, "!")
    await waitFor(() =>
      expect(result.current?.live_text).toBe("Hello, all of it!")
    )
  })

  it("reads a run every 10 s with its stream and never in a hidden tab", async () => {
    const { reads } = serve()
    await openLiveRun()
    const before = reads()
    await wait(9_000)
    expect(reads()).toBe(before)
    await wait(1_500)
    expect(reads()).toBe(before + 1)
    hide(true)
    expect(FakeEventSource.open()).toEqual([])
    await wait(60_000)
    expect(reads()).toBe(before + 1)
    hide(false)
    await waitFor(() => expect(openPaths()).toEqual(["runs/r1"]))
  })

  it("reads the final state and closes when the run ends", async () => {
    const { server, reads } = serve()
    const { result } = await openLiveRun()
    server.run = request()
    emit("run.ended", { run_id: "r1", state: "succeeded", claim_epoch: 1 })
    expect(FakeEventSource.open()).toEqual([])
    await waitFor(() => expect(result.current?.state).toBe("succeeded"))
    const before = reads()
    await wait(60_000)
    expect(reads()).toBe(before)
    expect(FakeEventSource.instances).toHaveLength(1)
  })
})

describe("a page with a working run", () => {
  it("opens no stream for a run no worker holds", async () => {
    serve(working({ state: "queued", status: "queued", live_text: null }))
    await openRun()
    await wait(100)
    expect(FakeEventSource.instances).toEqual([])
  })

  it("gives the page's place to a dashboard or live tail and polls", async () => {
    const { reads } = serve()
    const release = holdPageStream()
    await openRun()
    const before = reads()
    await wait(3_100)
    expect(FakeEventSource.instances).toEqual([])
    expect(reads()).toBeGreaterThanOrEqual(before + 3)
    act(release)
    await waitFor(() => expect(openPaths()).toEqual(["runs/r1"]))
  })

  it("streams the run in place of its chat until the run ends", async () => {
    const { server } = serve()
    renderHook(
      () => {
        useChatEvents("c1", true)
        return useShownRun("r1")
      },
      { wrapper: wrapper() }
    )
    await waitFor(() => expect(openPaths()).toEqual(["runs/r1"]))
    server.run = request()
    emit("run.ended", { run_id: "r1", state: "succeeded", claim_epoch: 1 })
    await waitFor(() => expect(openPaths()).toEqual(["chats/c1"]))
  })

  it("streams one run at a time and shares its stream", async () => {
    const { server } = serve()
    const reserve = vi.spyOn(panelRequestLimiter, "reserve")
    const { unmount } = renderHook(
      () => [useShownRun("r1"), useShownRun("r1"), useShownRun("r2")],
      { wrapper: wrapper() }
    )
    await wait(200)
    expect(openPaths()).toEqual(["runs/r1"])
    expect(reserve).toHaveBeenCalledTimes(1)
    server.run = request()
    emit("run.ended", { run_id: "r1", state: "succeeded", claim_epoch: 1 })
    server.run = working()
    await wait(200)
    unmount()
    expect(FakeEventSource.open()).toEqual([])
  })
})
