import { afterEach, describe, expect, it } from "bun:test"
import { z, ZodError } from "zod"
import { ClaimClient, McpClient, ProtocolError, isRetryable } from "../src/mcp"
import {
  McpError,
  McpHttpError,
  connectionClosed,
  requestTimeout,
} from "../src/mcp/errors"
import {
  ToolError,
  callMetaKey,
  codeRunMetaKey,
  conversationMetaKey,
  parseToolError,
  runMetaKey,
  turnMetaKey,
} from "../src/protocol"
import { type FakeServer, type ToolAnswer, startMcpServer } from "./mcpServer"

const runId = "11111111-1111-4111-8111-111111111111"
const servers: FakeServer[] = []
const clients: McpClient[] = []

afterEach(async () => {
  await Promise.all(clients.splice(0).map((c) => c.close()))
  for (const server of servers.splice(0)) {
    server.stop()
  }
})

function serve(
  answer: (name: string, args: unknown) => ToolAnswer = () => ({ text: "{}" }),
  token = "t0k"
) {
  const server = startMcpServer(token, (call) => answer(call.name, call.args))
  servers.push(server)
  return server
}

function client(server: FakeServer, token = "t0k"): McpClient {
  const c = new McpClient(server.url, token)
  clients.push(c)
  return c
}

describe("the MCP client", () => {
  it("lists tools with their read-only mark and sends the bearer token", async () => {
    const server = serve()
    const specs = await client(server).listTools(5_000)
    expect(specs).toEqual([
      {
        name: "lint_query",
        description: "Checks a query.",
        inputSchema: { type: "object", properties: {} },
        readOnly: true,
      },
    ])
  })

  it("sends the turn and the call hints as _meta and reads the run meta back", async () => {
    const server = serve(() => ({
      text: "a",
      meta: {
        [runMetaKey]: {
          settled: "saved",
          build: { saves: 1, panels: 1, planned_panels: 2 },
        },
      },
    }))
    const turn = { id: "t", calls: 1, saves: 1 }
    const reply = await client(server).callTool(
      "create_dashboard",
      { title: "x" },
      turn,
      5_000,
      undefined,
      { step: "checked" }
    )
    expect(reply).toEqual({
      content: "a",
      isError: false,
      structured: undefined,
      meta: {
        settled: "saved",
        build: { saves: 1, panels: 1, planned_panels: 2 },
      },
    })
    expect(server.calls[0]).toMatchObject({
      name: "create_dashboard",
      args: { title: "x" },
      meta: { [turnMetaKey]: turn, [callMetaKey]: { step: "checked" } },
      authorization: "Bearer t0k",
    })
  })

  it("sends a code run id and a conversation as _meta keys of their own only when given one", async () => {
    const server = serve()
    const c = client(server)
    await c.callTool(
      "query_range",
      {},
      undefined,
      5_000,
      undefined,
      undefined,
      runId
    )
    await c.callTool("query_range", {}, undefined, 5_000)
    expect(server.calls[0]?.meta).toEqual({ [codeRunMetaKey]: runId })
    expect(server.calls[1]?.meta).toBeUndefined()
    await c.callTool(
      "ask_person",
      {},
      undefined,
      5_000,
      undefined,
      undefined,
      undefined,
      "words"
    )
    expect(server.calls[2]?.meta).toEqual({ [conversationMetaKey]: "words" })
  })

  it("sends no _meta without a turn or hints and ignores run meta it cannot read", async () => {
    const server = serve(() => ({
      text: "oops",
      isError: true,
      meta: { [runMetaKey]: { settled: "nope" } },
    }))
    const reply = await client(server).callTool("x", {}, undefined, 5_000)
    expect(reply).toMatchObject({
      content: "oops",
      isError: true,
      meta: { settled: null, build: null },
    })
    expect(server.calls[0]?.meta).toBeUndefined()
  })

  it("does not retry a server that refuses the token", async () => {
    const server = serve()
    const error: unknown = await client(server, "wrong")
      .listTools(5_000)
      .catch((e: unknown) => e)
    expect(error).toBeInstanceOf(McpHttpError)
    expect(error).toMatchObject({ status: 401 })
    expect(isRetryable(error)).toBe(false)
  })

  it("reconnects after the server went away", async () => {
    const first = serve(() => ({ text: "one" }))
    const c = client(first)
    expect((await c.callTool("x", {}, undefined, 5_000)).content).toBe("one")
    first.stop()
    await expect(c.callTool("x", {}, undefined, 5_000)).rejects.toBeDefined()
    const second = startMcpServer("t0k", () => ({ text: "two" }), {
      port: first.port,
    })
    servers.push(second)
    expect((await c.callTool("x", {}, undefined, 5_000)).content).toBe("two")
  })

  it("reports a slow call as a request timeout it can retry, and still answers after three", async () => {
    const held: Array<() => void> = []
    const server = startMcpServer("t0k", (call) =>
      call.name === "slow"
        ? new Promise<ToolAnswer>((resolve) => {
            held.push(() => {
              resolve({ text: "late" })
            })
          })
        : { text: "fast" }
    )
    servers.push(server)
    const c = client(server)
    for (let i = 0; i < 3; i++) {
      const error: unknown = await c
        .callTool("slow", {}, undefined, 30)
        .catch((e: unknown) => e)
      expect(error).toBeInstanceOf(McpError)
      expect(isRetryable(error)).toBe(true)
    }
    expect((await c.callTool("fast", {}, undefined, 5_000)).content).toBe(
      "fast"
    )
    for (const release of held) {
      release()
    }
  })

  it("does not drop the connection for a call the caller aborted", async () => {
    const server = serve(() => ({ text: "ok" }))
    const c = client(server)
    const controller = new AbortController()
    controller.abort()
    await expect(
      c.callTool("x", {}, undefined, 5_000, controller.signal)
    ).rejects.toBeDefined()
    expect((await c.callTool("x", {}, undefined, 5_000)).content).toBe("ok")
  })

  it("closes a client that never connected", async () => {
    await new McpClient(new URL("http://127.0.0.1:1/mcp"), "t").close()
  })

  it("parses a claim tool's structured answer, else its JSON text", async () => {
    const shape = z.object({ state: z.string() })
    const structured = serve(() => ({
      text: "not json",
      structured: { state: "queued" },
    }))
    expect(await client(structured).claimTool("x", {}, shape, 5_000)).toEqual({
      state: "queued",
    })
    const text = serve(() => ({ text: '{"state":"running"}' }))
    expect(await client(text).claimTool("x", {}, shape, 5_000)).toEqual({
      state: "running",
    })
  })

  it("turns a claim tool error into a ToolError and a bad answer into a ProtocolError", async () => {
    const shape = z.object({ state: z.string() })
    const refused = serve(() => ({
      text: '{"code":"not_your_run","message":"gone"}',
      isError: true,
    }))
    await expect(
      client(refused).claimTool("x", {}, shape, 5_000)
    ).rejects.toMatchObject({ code: "not_your_run", message: "gone" })
    const odd = serve(() => ({ text: "[]" }))
    await expect(client(odd).claimTool("x", {}, shape, 5_000)).rejects.toThrow(
      new ProtocolError("x answered a shape the harness cannot read")
    )
  })
})

describe("the claim client", () => {
  it("calls each claim tool with input that meets the server's schema", async () => {
    const answers: Record<string, unknown> = {
      claim_run: { run: null, retry_after_seconds: 2 },
      claim_draft: { draft: null },
      get_run_brief: { reason: "conflict", brief: { request: 1 } },
      report_run: { state: "running" },
      finish_run: { state: "succeeded" },
      release_run: { state: "queued" },
      finish_draft: { done: true },
    }
    const server = serve((name) => ({
      text: JSON.stringify(answers[name] ?? {}),
    }))
    const claims = new ClaimClient(client(server))
    const ref = { run_id: runId, attempt: 1 }
    const usage = {
      provider: "p",
      model: "m",
      input_tokens: 0,
      output_tokens: 0,
      cache_read_tokens: 0,
      cache_write_tokens: 0,
      model_calls: 0,
      failed_calls: 0,
      retries: 0,
      compactions: 0,
      renewals: 0,
      model_ms: 0,
      max_save_output_tokens: 0,
    }
    expect(await claims.claimRun(30)).toEqual({
      run: null,
      retry_after_seconds: 2,
    })
    expect(await claims.claimDraft(30)).toEqual({ draft: null })
    expect(await claims.getRunBrief({ ...ref, reason: "conflict" })).toEqual({
      reason: "conflict",
      brief: null,
    })
    expect(await claims.reportRun({ ...ref, text: "hi" })).toEqual({
      state: "running",
      stop: false,
    })
    expect(
      await claims.finishRun({ ...ref, outcome: "succeeded", usage })
    ).toEqual({ state: "succeeded", restarted: false })
    expect(await claims.releaseRun(ref)).toEqual({ state: "queued" })
    expect(await claims.finishDraft({ id: "d", duration_ms: 1 })).toEqual({
      done: true,
      results: [],
    })
    expect(server.calls.map((c) => c.name)).toEqual(Object.keys(answers))
  })

  it("refuses input the protocol does not allow before sending it", () => {
    const server = serve()
    const claims = new ClaimClient(client(server))
    expect(() => claims.claimRun(31)).toThrow(ZodError)
    expect(server.calls).toEqual([])
  })

  it("opens a run's tools on the run session's URL and token", async () => {
    const server = serve(() => ({ text: "x" }), "obt_run")
    const claims = new ClaimClient(client(server))
    const tools = claims.openRun({ url: server.url.href, token: "obt_run" })
    expect((await tools.callTool("a", {}, undefined, 5_000)).content).toBe("x")
    await tools.close()
    expect(server.calls[0]?.authorization).toBe("Bearer obt_run")
  })
})

describe("isRetryable", () => {
  it.each([
    [new ToolError("x", "y"), false],
    [new ProtocolError("x"), false],
    [new ZodError([]), false],
    [new McpHttpError(404, "x"), true],
    [new McpHttpError(408, "x"), true],
    [new McpHttpError(429, "x"), true],
    [new McpHttpError(502, "x"), true],
    [new McpHttpError(400, "x"), false],
    [new McpHttpError(200, "x"), false],
    [new McpError(requestTimeout, "x"), true],
    [new McpError(connectionClosed, "x"), true],
    [new McpError(-32602, "x"), false],
    [new TypeError("fetch failed"), true],
  ])("treats %p as retryable: %p", (error, want) => {
    expect(isRetryable(error)).toBe(want)
  })
})

describe("parseToolError", () => {
  it.each([
    ['{"code":"conflict","message":"m"}', "conflict", "m"],
    ['{"code":"conflict"}', "conflict", ""],
    ["  plain failure \n", "tool_error", "plain failure"],
    ['{"message":"no code"}', "tool_error", '{"message":"no code"}'],
  ])("reads %j", (text, code, message) => {
    expect(parseToolError(text)).toMatchObject({ code, message })
  })
})
