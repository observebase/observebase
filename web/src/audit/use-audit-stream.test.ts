import { act, renderHook } from "@testing-library/react"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture } from "@/test/api-fixtures"

import { FakeStream, lastEventIdOf, refusedStream } from "./stream-fake"
import { useAuditStream } from "./use-audit-stream"

const event = fixture(componentSchemas.AuditEvent, {
  id: "0b6a2f4e-7c8d-4e9f-a0b1-c2d3e4f5a601",
  action: "run.started",
  outcome: "success",
})

let answers: (Response | Error)[] = []
let requests: {
  url: string
  after: string | null
  aborted: () => boolean | undefined
}[] = []

beforeEach(() => {
  vi.useFakeTimers()
  vi.spyOn(Math, "random").mockReturnValue(1)
  answers = []
  requests = []
  vi.stubGlobal("fetch", (url: string, init: RequestInit) => {
    requests.push({
      url,
      after: lastEventIdOf(init),
      aborted: () => init.signal?.aborted,
    })
    const answer = answers.shift() ?? new FakeStream().response
    return answer instanceof Error
      ? Promise.reject(answer)
      : Promise.resolve(answer)
  })
})

afterEach(() => {
  vi.useRealTimers()
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
})

function follow(initial = { q: "", enabled: true }) {
  const seen: string[] = []
  const hook = renderHook(
    (props: { q: string; enabled: boolean }) =>
      useAuditStream({
        ...props,
        onEvent: (received) => seen.push(received.action),
        onRestart: () => seen.push("restart"),
        onStop: (message) => seen.push(message),
      }),
    { initialProps: initial }
  )
  return { ...hook, seen }
}

function wait(ms = 0) {
  return act(() => vi.advanceTimersByTimeAsync(ms))
}

describe("following the audit stream", () => {
  it("asks for nothing until it is turned on", async () => {
    const { result, rerender } = follow({ q: "", enabled: false })
    await wait(10_000)
    expect(requests).toHaveLength(0)
    rerender({ q: "", enabled: true })
    await wait()
    expect(requests).toHaveLength(1)
    expect(result.current.connected).toBe(false)
  })

  it("resumes after the last event when the server closes the stream", async () => {
    const stream = new FakeStream()
    answers = [stream.response]
    const { result, seen } = follow()
    await wait()
    stream.frame("ready", {})
    stream.frame("audit", event, "7")
    await wait()
    expect(result.current.connected).toBe(true)
    stream.end()
    await wait()
    expect(result.current.connected).toBe(false)
    expect(requests).toHaveLength(1)
    await wait(3_000)
    expect(requests.map((request) => request.after)).toEqual([null, "7"])
    expect(seen).toEqual(["run.started"])
  })

  it("waits as long as the server asked before it resumes", async () => {
    const stream = new FakeStream()
    answers = [stream.response]
    follow()
    await wait()
    stream.write("retry: 9000\n\n")
    stream.end()
    await wait(8_900)
    expect(requests).toHaveLength(1)
    await wait(200)
    expect(requests).toHaveLength(2)
  })

  it("waits longer after each failure and starts over once connected", async () => {
    const stream = new FakeStream()
    answers = [
      new TypeError("offline"),
      refusedStream(503, "unavailable"),
      refusedStream(429, "rate_limited"),
      stream.response,
      new TypeError("offline"),
    ]
    const { seen } = follow()
    const times: number[] = []
    let known = 0
    for (let elapsed = 0; elapsed <= 20_000; elapsed += 100) {
      await wait(elapsed === 0 ? 0 : 100)
      if (requests.length > known) times.push(elapsed)
      known = requests.length
      if (known === 4) break
    }
    const [first = 0, second = 0, third = 0, fourth = 0] = times
    expect(third - second).toBeGreaterThan(second - first)
    expect(fourth - third).toBeGreaterThan(third - second)
    stream.frame("ready", {})
    await wait()
    stream.drop()
    await wait(second - first + 100)
    expect(requests).toHaveLength(5)
    expect(seen).toEqual([])
  })

  it("starts over and says so once when it can no longer resume", async () => {
    const stream = new FakeStream()
    const next = new FakeStream()
    answers = [
      stream.response,
      refusedStream(400, "cursor_expired"),
      next.response,
    ]
    const { seen } = follow()
    await wait()
    stream.frame("ready", {}, "5")
    stream.end()
    await wait(3_000)
    expect(requests.map((request) => request.after)).toEqual([null, "5", null])
    expect(seen).toEqual([])
    next.frame("ready", {})
    next.frame("ready", {})
    await wait()
    expect(seen).toEqual(["restart"])
  })

  it.each([
    [
      "a query it refuses",
      refusedStream(400, "bad"),
      "Live tail stopped: refused bad",
    ],
    [
      "a query it cannot follow",
      refusedStream(422, "slow"),
      "Live tail stopped: refused slow",
    ],
    [
      "a session that ended",
      refusedStream(401, "unauthorized"),
      "Live tail stopped: sign in again.",
    ],
  ])("stops for good on %s", async (_, answer, message) => {
    answers = [answer]
    const { result, seen } = follow()
    await wait(60_000)
    expect(requests).toHaveLength(1)
    expect(seen).toEqual([message])
    expect(result.current.connected).toBe(false)
  })

  it("stops with the error the stream reports", async () => {
    const stream = new FakeStream()
    answers = [stream.response]
    const { seen } = follow()
    await wait()
    stream.frame("ready", {})
    stream.frame("error", { code: "query_too_expensive" })
    await wait(60_000)
    expect(requests).toHaveLength(1)
    expect(seen).toEqual([
      "Live tail stopped: this query is too slow to follow. Narrow it and turn live tail on again.",
    ])
  })

  it("skips an event it cannot read", async () => {
    const stream = new FakeStream()
    answers = [stream.response]
    const { seen } = follow()
    await wait()
    stream.frame("audit", { id: 4 }, "1")
    stream.frame("audit", event, "2")
    await wait()
    expect(seen).toEqual(["run.started"])
  })

  it("follows a new query from its start and lets go of the old one", async () => {
    const stream = new FakeStream()
    answers = [stream.response]
    const { rerender, unmount } = follow({ q: "actor:ada", enabled: true })
    await wait()
    stream.frame("ready", {}, "5")
    await wait()
    rerender({ q: "actor:bob", enabled: true })
    await wait()
    expect(requests.map(({ url, after }) => [url, after])).toEqual([
      ["/api/v1/audit/stream?q=actor%3Aada", null],
      ["/api/v1/audit/stream?q=actor%3Abob", null],
    ])
    expect(requests.map(({ aborted }) => aborted())).toEqual([true, false])
    unmount()
    await wait(60_000)
    expect(requests).toHaveLength(2)
    expect(requests[1]?.aborted()).toBe(true)
  })
})
