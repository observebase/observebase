import { act, renderHook } from "@testing-library/react"
import { QueryClientProvider } from "@tanstack/react-query"
import type { ReactNode } from "react"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"

import { useLiveDashboardStreams } from "@/dashboards/live/live-streams"
import { fakeServer } from "@/test/fake-server"
import { testQueryClient } from "@/test/render"

import { isActive, useRevisions } from "./queries"

beforeEach(() => {
  vi.useFakeTimers()
})

afterEach(() => {
  vi.useRealTimers()
  useLiveDashboardStreams.setState({ liveSince: {} })
})

function wait(ms: number) {
  return act(() => vi.advanceTimersByTimeAsync(ms))
}

function streamIs(state: "live" | "down") {
  act(() =>
    useLiveDashboardStreams.getState().setLive("dash1", state === "live")
  )
}

async function mount() {
  const revision = { id: "r2", status: "running" }
  const server = fakeServer({
    "GET /dashboards/{id}/revisions": (request) =>
      request.search.includes("cursor=next")
        ? { revisions: [{ ...revision }], next_cursor: null }
        : {
            revisions: [{ id: "r1", status: "succeeded" }],
            next_cursor: "next",
          },
  })
  const queryClient = testQueryClient()
  const { result } = renderHook(() => useRevisions("dash1"), {
    wrapper: ({ children }: { children: ReactNode }) => (
      <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
    ),
  })
  await wait(100)
  return {
    revision,
    ids: () => result.current.data?.map(({ id }) => id),
    reads: () => server.calls("GET", "/dashboards/dash1/revisions").length / 2,
  }
}

describe("revisions", () => {
  it.each([
    ["queued", true],
    ["running", true],
    ["succeeded", false],
    ["failed", false],
  ] as const)("treats a %s revision as active: %s", (status, active) => {
    expect(isActive(status)).toBe(active)
  })

  it("follows every page and, without a stream, polls only while one is active", async () => {
    const { revision, ids, reads } = await mount()
    expect(ids()).toEqual(["r1", "r2"])
    expect(reads()).toBe(1)
    revision.status = "succeeded"
    await wait(5_000)
    expect(reads()).toBe(2)
    await wait(20_000)
    expect(reads()).toBe(2)
  })

  it("stops once it has read them under a live stream, and starts again when the stream drops", async () => {
    const { reads } = await mount()
    streamIs("live")
    await wait(10_000)
    const settled = reads()
    expect(settled).toBeGreaterThan(1)
    await wait(60_000)
    expect(reads()).toBe(settled)
    streamIs("down")
    await wait(10_000)
    expect(reads()).toBe(settled + 2)
  })
})
