import { act, cleanup, render, screen } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { describe, expect, it, vi } from "vitest"

import { must } from "@/test/must"

import showPanelResult from "./fixtures/show-panel-result.json"
import { connect, protocolVersion } from "./host"
import { chartHeightFor, McpPanel, viewOf } from "./mcp-panel"
import { failureOf, isHttpUrl, payloadOf } from "./payload"
import { rangeCaption } from "./range-caption"

type Posted = {
  id?: number | string
  method?: string
  params?: unknown
  result?: unknown
  error?: { code: number; message: string }
}

function frames(opened: Window | null = null) {
  const posted: Posted[] = []
  const listeners = new Set<(event: MessageEvent) => void>()
  const target = {
    postMessage: vi.fn((message: Posted) => posted.push(message)),
  } as unknown as Window
  const open = vi.fn(() => opened)
  const self = {
    innerWidth: 800,
    addEventListener: (_: string, listener: (event: MessageEvent) => void) =>
      listeners.add(listener),
    removeEventListener: (_: string, listener: (event: MessageEvent) => void) =>
      listeners.delete(listener),
    open,
  } as unknown as Window
  function send(data: unknown, source: unknown = target) {
    for (const listener of listeners) {
      listener({ source, data } as MessageEvent)
    }
  }
  function answer(method: string, result: unknown) {
    const request = must(posted.find((message) => message.method === method))
    send({ jsonrpc: "2.0", id: request.id, result })
  }
  return { posted, listeners, target, self, open, send, answer }
}

describe("the MCP Apps host connection", () => {
  it("initializes, then reports context, results, sizes and links", async () => {
    const page = frames()
    const handlers = {
      onToolResult: vi.fn(),
      onToolCancelled: vi.fn(),
      onContext: vi.fn(),
    }
    const connecting = connect(page.target, page.self, handlers)
    expect(page.posted[0]).toEqual({
      jsonrpc: "2.0",
      id: 1,
      method: "ui/initialize",
      params: {
        appInfo: { name: "observebase-panel", version: "1.0.0" },
        appCapabilities: { availableDisplayModes: ["inline"] },
        protocolVersion,
      },
    })
    page.answer("ui/initialize", { hostContext: { theme: "dark" } })
    const host = await connecting

    expect(page.posted[1]).toMatchObject({
      method: "ui/notifications/initialized",
    })
    expect(handlers.onContext).toHaveBeenLastCalledWith({ theme: "dark" })

    page.send({
      jsonrpc: "2.0",
      method: "ui/notifications/host-context-changed",
      params: { timeZone: "UTC", theme: "sepia" },
    })
    expect(host.context()).toEqual({ theme: "dark" })
    page.send({
      jsonrpc: "2.0",
      method: "ui/notifications/host-context-changed",
      params: { timeZone: "UTC" },
    })
    expect(host.context()).toEqual({ theme: "dark", timeZone: "UTC" })

    page.send({
      jsonrpc: "2.0",
      method: "ui/notifications/tool-result",
      params: { isError: true },
    })
    expect(handlers.onToolResult).toHaveBeenCalledWith({ isError: true })
    page.send({ jsonrpc: "2.0", method: "ui/notifications/tool-cancelled" })
    expect(handlers.onToolCancelled).toHaveBeenCalled()

    host.reportSize(300, 200)
    expect(page.posted.at(-1)).toMatchObject({
      method: "ui/notifications/size-changed",
      params: { width: 300, height: 200 },
    })

    const opening = host.openLink("https://example.test/d/1")
    page.answer("ui/open-link", {})
    await expect(opening).resolves.toBeUndefined()

    const refused = host.openLink("https://example.test/d/2")
    const last = must(page.posted.at(-1))
    page.send({
      jsonrpc: "2.0",
      id: last.id,
      error: { code: -1, message: "blocked" },
    })
    await expect(refused).rejects.toThrow("blocked")

    host.disconnect()
    expect(page.listeners.size).toBe(0)
  })

  it("rejects requests still waiting when it disconnects", async () => {
    const page = frames()
    const connecting = connect(page.target, page.self, {
      onToolResult: vi.fn(),
      onToolCancelled: vi.fn(),
      onContext: vi.fn(),
    })
    page.answer("ui/initialize", {})
    const host = await connecting

    const first = host.openLink("https://example.test/d/1")
    const second = host.openLink("https://example.test/d/2")
    const settled = Promise.allSettled([first, second])
    const requests = page.posted.filter(
      (message) => message.method === "ui/open-link"
    )
    host.disconnect()

    const results = await settled
    expect(results.map((result) => result.status)).toEqual([
      "rejected",
      "rejected",
    ])
    for (const request of requests) {
      page.send({ jsonrpc: "2.0", id: request.id, result: {} })
    }
    await expect(first).rejects.toThrow("disconnected")
  })

  it("answers pings and teardown, refuses unknown methods and ignores strangers", async () => {
    const page = frames()
    const connecting = connect(page.target, page.self, {
      onToolResult: vi.fn(),
      onToolCancelled: vi.fn(),
      onContext: vi.fn(),
    })
    page.answer("ui/initialize", "not an object")
    await expect(connecting).resolves.toBeDefined()

    page.send({ jsonrpc: "2.0", id: 7, method: "ping" })
    page.send({ jsonrpc: "2.0", id: 8, method: "ui/resource-teardown" })
    page.send({ jsonrpc: "2.0", id: 9, method: "tools/call" })
    page.send({ jsonrpc: "2.0", method: "tools/call" })
    page.send({ jsonrpc: "2.0", id: 10, method: "ping" }, {})
    page.send({ hello: "world" })
    page.send({ jsonrpc: "2.0", id: 99, result: {} })
    page.send({ jsonrpc: "2.0", result: {} })

    expect(page.posted.slice(2)).toEqual([
      { jsonrpc: "2.0", id: 7, result: {} },
      { jsonrpc: "2.0", id: 8, result: {} },
      {
        jsonrpc: "2.0",
        id: 9,
        error: { code: -32601, message: "method not found" },
      },
    ])
  })
})

describe("panel payloads", () => {
  const payload = must(payloadOf(showPanelResult))

  it("reads the panel the server sent", () => {
    expect(payload.title).toBe("Requests per second by route")
    expect(viewOf(showPanelResult)).toEqual({ kind: "ready", payload })
  })

  it.each([
    [
      { isError: true, content: [{ type: "text", text: "no access" }] },
      "no access",
    ],
    [{ structuredContent: { title: "x" } }, "The panel could not be shown."],
    [
      {
        structuredContent: {
          ...showPanelResult.structuredContent,
          panel: { type: "text" },
        },
      },
      "The panel could not be shown.",
    ],
  ])("explains a result it cannot show %#", (result, message) => {
    expect(payloadOf(result)).toBeUndefined()
    expect(failureOf(result)).toBe(message)
    expect(viewOf(result)).toEqual({ kind: "problem", message })
  })

  it("captions the range in the given zone and falls back to the raw range", () => {
    expect(rangeCaption(payload, "UTC")).toMatch(/ to .* UTC$/)
    const raw = {
      ...payload,
      data: { ...payload.data, meta: { ...payload.data.meta, from: "nope" } },
    }
    expect(rangeCaption(raw, "UTC")).toBe(`${payload.from} to ${payload.to}`)
  })

  it.each([
    ["https://example.test/d/1", true],
    ["http://example.test/d/1", true],
    ["/explore/metrics/fake?from=now-1h", true],
    ["javascript:alert(1)", false],
    ["java\nscript:alert(1)", false],
    ["data:text/html,<p>x</p>", false],
    ["file:///etc/passwd", false],
    ["vbscript:x", false],
    ["http://[bad", false],
  ])("judges %j as an http link: %s", (url, allowed) => {
    expect(isHttpUrl(url)).toBe(allowed)
  })

  it("refuses a payload whose open_url is not http or https", () => {
    const result = {
      structuredContent: {
        ...showPanelResult.structuredContent,
        open_url: "javascript:alert(1)",
      },
    }
    expect(payloadOf(result)).toBeUndefined()
    expect(viewOf(result)).toEqual({
      kind: "problem",
      message: "The panel could not be shown.",
    })
  })

  it.each([
    [undefined, 360],
    [{ height: 200 }, 192],
    [{ height: 4 }, 0],
    [{ maxHeight: 1000 }, 360],
    [{ maxHeight: 100 }, 92],
  ])("sizes the chart for %j as %i", (dimensions, height) => {
    expect(chartHeightFor(dimensions)).toBe(height)
  })
})

describe("McpPanel", () => {
  async function started(opened: Window | null = null) {
    const page = frames(opened)
    render(<McpPanel target={page.target} self={page.self} />)
    expect(screen.getByRole("status")).toHaveTextContent(
      "Waiting for the panel."
    )
    await act(async () => {
      page.answer("ui/initialize", {
        hostContext: { containerDimensions: { maxHeight: 300 } },
      })
      await Promise.resolve()
    })
    return page
  }

  it("shows the panel from a tool result and asks the host to open it", async () => {
    const page = await started()
    act(() =>
      page.send({
        jsonrpc: "2.0",
        method: "ui/notifications/tool-result",
        params: showPanelResult,
      })
    )
    expect(
      screen.getByRole("heading", { name: "Requests per second by route" })
    ).toBeInTheDocument()

    await userEvent.click(
      screen.getByRole("button", { name: "Open in Observebase" })
    )
    expect(page.posted.at(-1)).toMatchObject({
      method: "ui/open-link",
      params: { url: showPanelResult.structuredContent.open_url },
    })
  })

  it("opens the link itself when the host refuses, and says when that fails too", async () => {
    const page = await started(null)
    act(() =>
      page.send({
        jsonrpc: "2.0",
        method: "ui/notifications/tool-result",
        params: showPanelResult,
      })
    )
    await userEvent.click(
      screen.getByRole("button", { name: "Open in Observebase" })
    )
    const request = must(page.posted.at(-1))
    await act(async () => {
      page.send({ jsonrpc: "2.0", id: request.id, error: { message: "no" } })
      await Promise.resolve()
    })
    expect(page.open).toHaveBeenCalledWith(
      showPanelResult.structuredContent.open_url,
      "_blank",
      "noopener"
    )
    expect(
      await screen.findByText("The host did not open the link.")
    ).toBeInTheDocument()
  })

  it("does not open the link itself when the panel closes while the host is asked", async () => {
    const page = await started(null)
    act(() =>
      page.send({
        jsonrpc: "2.0",
        method: "ui/notifications/tool-result",
        params: showPanelResult,
      })
    )
    await userEvent.click(
      screen.getByRole("button", { name: "Open in Observebase" })
    )
    await act(async () => {
      cleanup()
      await Promise.resolve()
    })
    expect(page.open).not.toHaveBeenCalled()
  })

  it.each([
    [
      { jsonrpc: "2.0", method: "ui/notifications/tool-cancelled" },
      "The query was cancelled.",
    ],
    [
      {
        jsonrpc: "2.0",
        method: "ui/notifications/tool-result",
        params: { isError: true, content: [{ type: "text", text: "denied" }] },
      },
      "denied",
    ],
  ])("says why no panel is shown %#", async (message, text) => {
    const page = await started()
    act(() => page.send(message))
    expect(screen.getByRole("status")).toHaveTextContent(text)
  })

  it("says when the host never answers the handshake", async () => {
    const page = frames()
    render(<McpPanel target={page.target} self={page.self} />)
    await act(async () => {
      page.send({ jsonrpc: "2.0", id: 1, error: { message: "nope" } })
      await Promise.resolve()
    })
    expect(screen.getByRole("status")).toHaveTextContent(
      "The host did not answer."
    )
  })
})
