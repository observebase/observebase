import { QueryClientProvider, useQuery } from "@tanstack/react-query"
import { act, renderHook } from "@testing-library/react"
import type { ReactNode } from "react"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import type { ActivityEvent } from "@/live/activity-match"
import { ActivityStreamProvider } from "@/live/activity-stream"
import { fixture } from "@/test/api-fixtures"
import { FakeEventSource } from "@/test/fake-event-source"
import { must } from "@/test/must"
import { testQueryClient } from "@/test/render"
import { fakeApi } from "@/test/signed-in"
import { request } from "@/test/thread-fixtures"

import {
  observebaseRequestQuery,
  useCreateObservebaseRequest,
  useObservebaseRequest,
  type ObservebaseRequest,
} from "./queries"
import { useRunEvents } from "./use-run-events"
import { useRunsLive } from "./use-runs-live"

type State = ObservebaseRequest["state"]

function serve(states: Record<string, State>) {
  const api = fakeApi(
    Object.fromEntries(
      Object.keys(states).map((id) => [
        `GET /runs/${id}`,
        () => ({
          request: request({
            id,
            state: must(states[id]),
            status: states[id] === "succeeded" ? "succeeded" : "running",
          }),
        }),
      ])
    )
  )
  return (id: string) => api.sent("GET", `/runs/${id}`).length
}

function LiveRuns({ children }: { children: ReactNode }) {
  useRunsLive()
  return children
}

async function mount<Result>(read: () => Result) {
  const queryClient = testQueryClient()
  const hook = renderHook(read, {
    wrapper: ({ children }: { children: ReactNode }) => (
      <QueryClientProvider client={queryClient}>
        <ActivityStreamProvider>
          <LiveRuns>{children}</LiveRuns>
        </ActivityStreamProvider>
      </QueryClientProvider>
    ),
  })
  await wait(100)
  return hook
}

function wait(ms: number) {
  return act(() => vi.advanceTimersByTimeAsync(ms))
}

async function emit(name: string, data?: unknown) {
  act(() => must(FakeEventSource.open()[0]).emit(name, data))
  await wait(100)
}

function runEvent(type: ActivityEvent["type"], id: string) {
  return fixture(componentSchemas.ActivityEvent, {
    type,
    target: { kind: "run", id },
  })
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
  vi.useFakeTimers()
})

afterEach(() => {
  vi.useRealTimers()
  vi.restoreAllMocks()
})

describe("a run on the activity stream", () => {
  it("is read again on its own event and on no other run's", async () => {
    const states: Record<string, State> = { r1: "running", r2: "running" }
    const reads = serve(states)
    const { result } = await mount(() => ({
      first: useObservebaseRequest("r1").data,
      second: useObservebaseRequest("r2").data,
    }))
    states.r1 = "succeeded"
    await emit("activity", runEvent("run.succeeded", "r1"))
    expect(result.current.first?.state).toBe("succeeded")
    expect(reads("r1")).toBe(2)
    expect(reads("r2")).toBe(1)
  })

  it("is shown as running when it starts before the reply that queued it arrives", async () => {
    let reply: (body: unknown) => void = () => undefined
    fakeApi({
      "POST /runs": () =>
        new Promise((resolve) => {
          reply = resolve
        }),
      "GET /runs/r1": { request: request({ id: "r1", state: "running" }) },
    })
    const { result } = await mount(() => {
      const create = useCreateObservebaseRequest()
      const run = useQuery({
        ...observebaseRequestQuery("r1"),
        enabled: create.isSuccess,
      })
      return { create, state: run.data?.state }
    })
    act(() => result.current.create.mutate({ prompt: "why", kind: "ask" }))
    await emit("activity", runEvent("run.started", "r1"))
    reply({ request: request({ id: "r1", state: "queued" }) })
    await wait(100)
    expect(result.current.state).toBe("running")
  })

  it("is read again after a gap only while it works", async () => {
    const reads = serve({ r1: "running", r2: "succeeded" })
    await mount(() => [
      useObservebaseRequest("r1"),
      useObservebaseRequest("r2"),
    ])
    await emit("reset")
    expect(reads("r1")).toBe(2)
    expect(reads("r2")).toBe(1)
  })

  it("is polled every 10 seconds while it works, by however many views", async () => {
    const reads = serve({ r1: "running" })
    await mount(() => [
      useObservebaseRequest("r1"),
      useObservebaseRequest("r1"),
    ])
    await wait(9_000)
    expect(reads("r1")).toBe(1)
    await wait(20_000)
    expect(reads("r1")).toBe(3)
  })

  it.each([
    ["running", 11],
    ["canceling", 11],
    ["queued", 2],
    ["input_required", 2],
  ] as const)(
    "with its live text on screen while %s is read %i times in 10 seconds",
    async (state, count) => {
      const reads = serve({ r1: state })
      await mount(() => {
        const run = useObservebaseRequest("r1").data
        useRunEvents(run)
        useRunEvents(run)
      })
      await wait(10_000)
      expect(reads("r1")).toBeGreaterThanOrEqual(count - 1)
      expect(reads("r1")).toBeLessThanOrEqual(count)
    }
  )

  it("is not read in a hidden tab, and is read when the tab returns", async () => {
    const reads = serve({ r1: "running" })
    await mount(() => {
      useRunEvents(useObservebaseRequest("r1").data)
    })
    hide(true)
    await wait(60_000)
    expect(reads("r1")).toBe(1)
    hide(false)
    await emit("ready")
    expect(reads("r1")).toBe(2)
  })
})
