import { act, renderHook, waitFor } from "@testing-library/react"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"

import type { WireFrame } from "@/dashboards/queries"
import { FakeEventSource } from "@/test/fake-event-source"
import { must } from "@/test/must"
import { frame, str } from "@/test/panel-frames"

import { useLiveTail } from "./use-live-tail"

const now = Date.parse("2026-12-01T10:00:00Z")

function line(time: number, text: string): WireFrame {
  return frame([
    { name: "Time", type: "time", values: [time] },
    str("Line", [text]),
  ])
}

function lines(time: number, text: string) {
  return {
    frames: [line(time, text)],
    newest: new Date(time).toISOString(),
    truncated: false,
  }
}

function tail(initial: { running?: boolean; seed?: WireFrame[] } = {}) {
  const onFailed = vi.fn()
  const view = renderHook(
    (props: { running: boolean; session: number }) =>
      useLiveTail({
        uid: "loki",
        query: '{app="api"}',
        seed: initial.seed ?? [],
        onFailed,
        ...props,
      }),
    { initialProps: { running: initial.running ?? true, session: 1 } }
  )
  return { ...view, onFailed }
}

function stream(): FakeEventSource {
  return must(FakeEventSource.open().at(-1))
}

function from(source: FakeEventSource) {
  return new URL(source.url, "http://localhost").searchParams.get("from")
}

function emit(name: string, data?: unknown) {
  const source = stream()
  act(() => {
    if (data === undefined) source.emit(name)
    else source.emit(name, data)
  })
}

function drop() {
  const source = stream()
  act(() => source.loseConnection())
}

function setHidden(hidden: boolean) {
  vi.spyOn(document, "hidden", "get").mockReturnValue(hidden)
  act(() => {
    document.dispatchEvent(new Event("visibilitychange"))
  })
}

function answer(status: number, body: unknown) {
  const fetched = vi.fn(() => Promise.resolve(Response.json(body, { status })))
  vi.stubGlobal("fetch", fetched)
  return fetched
}

function texts(frames: readonly WireFrame[]) {
  return frames.flatMap((item) => must(item.fields[1]).values)
}

beforeEach(() => {
  vi.useFakeTimers({ now, shouldAdvanceTime: true })
})
afterEach(() => {
  vi.useRealTimers()
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
})

describe("the live tail", () => {
  it("starts ten seconds back, or at the newest line already shown", () => {
    const empty = tail()
    expect(from(stream())).toBe("2026-12-01T09:59:50.000Z")
    empty.unmount()
    tail({ seed: [line(now - 60_000, "a"), line(now - 30_000, "b")] })
    expect(from(stream())).toBe("2026-12-01T09:59:30.000Z")
  })

  it("adds the lines it has not shown yet", async () => {
    const { result } = tail({ seed: [line(now - 1000, "seen")] })
    expect(result.current.isFetching).toBe(true)
    emit("ready", { from: "x" })
    expect(result.current).toMatchObject({
      connection: "live",
      isFetching: false,
    })
    emit("lines", lines(now - 1000, "seen"))
    emit("lines", lines(now, "new"))
    await waitFor(() =>
      expect(texts(result.current.buffer.frames)).toEqual(["seen", "new"])
    )
    expect(result.current.buffer.received).toBe(1)
  })

  it("reconnects from the newest line the server sent", async () => {
    const { result, onFailed } = tail()
    emit("ready", { from: "x" })
    emit("lines", { ...lines(now, "last"), newest: "2026-12-01T10:00:07Z" })
    await waitFor(() =>
      expect(texts(result.current.buffer.frames)).toEqual(["last"])
    )
    drop()
    expect(result.current.connection).toBe("retrying")
    expect(FakeEventSource.open()).toHaveLength(0)
    act(() => {
      vi.advanceTimersByTime(1000)
    })
    expect(from(stream())).toBe("2026-12-01T10:00:07Z")
    emit("ready", { from: "x" })
    expect(result.current.connection).toBe("live")
    expect(onFailed).not.toHaveBeenCalled()
  })

  it("stops with the reason the server gives on the stream", async () => {
    const { result, onFailed } = tail()
    emit("ready", { from: "x" })
    emit("error", { code: "query_invalid", error: "Bad query" })
    await waitFor(() => expect(result.current.connection).toBe("failed"))
    expect(result.current.error).toMatchObject({
      code: "query_invalid",
      message: "Bad query",
    })
    expect(onFailed).toHaveBeenCalledTimes(1)
    expect(FakeEventSource.open()).toHaveLength(0)
  })

  it.each([
    [
      429,
      { code: "too_many_streams", error: "limit" },
      "You have 5 live tails open. Stop one to start another.",
    ],
    [403, { code: "forbidden", error: "No access" }, "No access"],
  ])(
    "asks why a stream that never opened was refused with %d",
    async (status, body, text) => {
      answer(status, body)
      const { result } = tail()
      drop()
      await waitFor(() => expect(result.current.connection).toBe("failed"))
      expect(result.current.error).toMatchObject({ status, message: text })
      act(() => {
        vi.advanceTimersByTime(60_000)
      })
      expect(FakeEventSource.open()).toHaveLength(0)
    }
  )

  it("tries again when the server cannot be reached", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(() => Promise.reject(new TypeError("offline")))
    )
    const { result } = tail()
    drop()
    await waitFor(() => expect(result.current.connection).toBe("retrying"))
    act(() => {
      vi.advanceTimersByTime(1000)
    })
    expect(FakeEventSource.open()).toHaveLength(1)
  })

  it("lets go of the stream only when the page stays hidden", () => {
    const { result } = tail()
    emit("ready", { from: "x" })
    setHidden(true)
    act(() => {
      vi.advanceTimersByTime(14_000)
    })
    setHidden(false)
    act(() => {
      vi.advanceTimersByTime(14_000)
    })
    expect(result.current.connection).toBe("live")
    setHidden(true)
    act(() => {
      vi.advanceTimersByTime(15_000)
    })
    expect(result.current.connection).toBe("suspended")
    expect(FakeEventSource.open()).toHaveLength(0)
    setHidden(false)
    expect(result.current.connection).toBe("connecting")
    expect(FakeEventSource.open()).toHaveLength(1)
  })

  it("does not reconnect while the page is hidden", () => {
    const { result } = tail()
    emit("ready", { from: "x" })
    drop()
    setHidden(true)
    act(() => {
      window.dispatchEvent(new Event("pagehide"))
      vi.advanceTimersByTime(60_000)
    })
    expect(result.current.connection).toBe("suspended")
    expect(FakeEventSource.open()).toHaveLength(0)
  })

  it("closes when stopped and starts empty in a new session", async () => {
    const { result, rerender } = tail()
    emit("ready", { from: "x" })
    emit("lines", lines(now, "first"))
    await waitFor(() => expect(result.current.buffer.received).toBe(1))
    rerender({ running: false, session: 1 })
    expect(result.current.connection).toBe("off")
    expect(FakeEventSource.open()).toHaveLength(0)
    expect(texts(result.current.buffer.frames)).toEqual(["first"])
    rerender({ running: true, session: 2 })
    expect(result.current.buffer.received).toBe(0)
    expect(result.current.connection).toBe("connecting")
  })
})
