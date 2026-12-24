import { afterEach, describe, expect, it, vi } from "vitest"

import { readSse, SseParser, type SseFrame } from "./sse"

describe("SseParser", () => {
  it("emits a frame per blank line with its event, data and id", () => {
    const parser = new SseParser()
    expect(
      parser.push(
        "event: step\ndata: one\ndata:two\nid: 7\n\n: comment\ndata\n\n"
      )
    ).toEqual([
      { event: "step", data: "one\ntwo", id: "7" },
      { event: "message", data: "", id: "7" },
    ])
    expect(parser.lastEventId).toBe("7")
  })

  it("joins a frame split across chunks and every kind of line break", () => {
    const parser = new SseParser("3")
    expect(parser.push("data: a")).toEqual([])
    expect(parser.push("b\r")).toEqual([])
    expect(parser.push("\n\r\n")).toEqual([
      { event: "message", data: "ab", id: "3" },
    ])
    expect(parser.push("data: c\r\r")).toEqual([
      { event: "message", data: "c", id: "3" },
    ])
  })

  it("reads retry, ignores bad retry and ids with NUL, and sends no frame without data", () => {
    const parser = new SseParser()
    expect(
      parser.push("retry: 2500\nretry: soon\nid: a\0b\nevent: x\n\n")
    ).toEqual([])
    expect(parser.retryMs).toBe(2500)
    expect(parser.lastEventId).toBe("")
  })
})

function streamResponse(chunks: string[], init: ResponseInit = {}) {
  const encoder = new TextEncoder()
  const body = new ReadableStream<Uint8Array>({
    start(controller) {
      for (const chunk of chunks) controller.enqueue(encoder.encode(chunk))
      controller.close()
    },
  })
  return new Response(body, {
    headers: { "content-type": "text/event-stream; charset=utf-8" },
    ...init,
  })
}

afterEach(() => {
  vi.unstubAllGlobals()
})

describe("readSse", () => {
  it("reads frames until the server closes and reports the last id and retry", async () => {
    const fetch = vi.fn(() =>
      Promise.resolve(
        streamResponse(["retry: 10\nid: 4\ndata: a\n\n", "data: b\n\n"])
      )
    )
    vi.stubGlobal("fetch", fetch)
    const frames: SseFrame[] = []
    const read = await readSse("/api/v1/events", {
      lastEventId: "2",
      signal: new AbortController().signal,
      onFrame: (frame) => frames.push(frame),
    })
    expect(frames.map((frame) => frame.data)).toEqual(["a", "b"])
    expect(read).toEqual({
      end: { kind: "closed" },
      lastEventId: "4",
      retryMs: 1000,
    })
    expect(fetch).toHaveBeenCalledWith(
      "/api/v1/events",
      expect.objectContaining({
        headers: { accept: "text/event-stream", "last-event-id": "2" },
        cache: "no-store",
      })
    )
  })

  it("reports a refusal with its body", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(() =>
        Promise.resolve(
          Response.json({ error: "no", code: "forbidden" }, { status: 403 })
        )
      )
    )
    const read = await readSse("/x", {
      lastEventId: "",
      signal: new AbortController().signal,
      onFrame: () => {},
    })
    expect(read.end).toMatchObject({
      kind: "refused",
      body: { code: "forbidden" },
    })
    expect(read.retryMs).toBeNull()
  })

  it("reports a response that is not a stream", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(() =>
        Promise.resolve(
          new Response("<html>", { headers: { "content-type": "Text/HTML" } })
        )
      )
    )
    const read = await readSse("/x", {
      lastEventId: "",
      signal: new AbortController().signal,
      onFrame: () => {},
    })
    expect(read.end).toEqual({ kind: "not-a-stream", contentType: "text/html" })
  })

  it("reports a dropped connection", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(() => Promise.reject(new TypeError("offline")))
    )
    const read = await readSse("/x", {
      lastEventId: "",
      signal: new AbortController().signal,
      onFrame: () => {},
    })
    expect(read.end).toEqual({ kind: "dropped" })
  })

  it("reports a stream that breaks while reading as dropped", async () => {
    const body = new ReadableStream<Uint8Array>({
      start(controller) {
        controller.error(new Error("reset"))
      },
    })
    vi.stubGlobal(
      "fetch",
      vi.fn(() =>
        Promise.resolve(
          new Response(body, {
            headers: { "content-type": "text/event-stream" },
          })
        )
      )
    )
    const read = await readSse("/x", {
      lastEventId: "",
      signal: new AbortController().signal,
      onFrame: () => {},
    })
    expect(read.end).toEqual({ kind: "dropped" })
  })

  it("stops delivering frames once the caller aborts", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(() =>
        Promise.resolve(
          streamResponse(["data: a\n\ndata: b\n\n", "data: c\n\n"])
        )
      )
    )
    const controller = new AbortController()
    const frames: string[] = []
    const read = await readSse("/x", {
      lastEventId: "",
      signal: controller.signal,
      onFrame: (frame) => {
        frames.push(frame.data)
        controller.abort()
      },
    })
    expect(frames).toEqual(["a"])
    expect(read.end).toEqual({ kind: "aborted" })
  })

  it("does not connect for a caller that already aborted", async () => {
    const fetch = vi.fn((_url: string, init: RequestInit) =>
      init.signal?.aborted === true
        ? Promise.reject(new DOMException("aborted", "AbortError"))
        : Promise.resolve(streamResponse([]))
    )
    vi.stubGlobal("fetch", fetch)
    const controller = new AbortController()
    controller.abort()
    const read = await readSse("/x", {
      lastEventId: "",
      signal: controller.signal,
      onFrame: () => {},
    })
    expect(read.end).toEqual({ kind: "aborted" })
  })

  it("closes the connection when the page goes into the back-forward cache", async () => {
    const fetch = vi.fn(
      (_url: string, init: RequestInit) =>
        new Promise<Response>((_, reject) => {
          init.signal?.addEventListener("abort", () =>
            reject(new DOMException("aborted"))
          )
        })
    )
    vi.stubGlobal("fetch", fetch)
    const reading = readSse("/x", {
      lastEventId: "",
      signal: new AbortController().signal,
      onFrame: () => {},
    })
    window.dispatchEvent(new Event("pagehide"))
    expect((await reading).end).toEqual({ kind: "dropped" })
  })
})
