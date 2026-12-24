import { afterEach, describe, expect, it } from "bun:test"
import { McpError as RpcError } from "@modelcontextprotocol/sdk/types.js"
import { McpClient, isRetryable } from "../src/mcp"
import {
  McpError,
  McpHttpError,
  connectionClosed,
  requestTimeout,
} from "../src/mcp/errors"
import { messageData } from "../src/mcp/sse"
import {
  type FakeServer,
  type ServerOptions,
  type ToolAnswer,
  startMcpServer,
} from "./mcpServer"

const wideText = "aé😀中\n\r\n b"
const servers: FakeServer[] = []
const clients: McpClient[] = []

afterEach(async () => {
  await Promise.all(clients.splice(0).map((c) => c.close()))
  for (const server of servers.splice(0)) {
    server.stop()
  }
})

function connect(
  options: ServerOptions = {},
  answer: (name: string) => ToolAnswer | Promise<ToolAnswer> = () => ({
    text: wideText,
  })
) {
  const server = startMcpServer("t", (call) => answer(call.name), options)
  servers.push(server)
  const client = new McpClient(server.url, "t")
  clients.push(client)
  return { server, client }
}

function call(
  client: McpClient,
  timeoutMs = 5_000,
  signal?: AbortSignal,
  name = "x"
) {
  return client.callTool(name, {}, undefined, timeoutMs, signal)
}

function failure(work: Promise<unknown>): Promise<unknown> {
  return work.then(
    () => undefined,
    (error: unknown) => error
  )
}

function chunksOf(bytes: Uint8Array, size: number): ReadableStream<Uint8Array> {
  let at = 0
  return new ReadableStream({
    async pull(controller) {
      await Promise.resolve()
      if (at >= bytes.length) {
        controller.close()
        return
      }
      controller.enqueue(bytes.slice(at, at + size))
      at += size
    },
  })
}

function rechunked(size: number, lineEnd: string) {
  return async (response: Response) => {
    if (response.headers.get("content-type") !== "text/event-stream") {
      return response
    }
    const text = (await response.text()).replaceAll("\n", lineEnd)
    const body = chunksOf(new TextEncoder().encode(text), size)
    return new Response(body, { headers: response.headers })
  }
}

function eventStream(text: string): Response {
  return new Response(text, {
    headers: { "content-type": "text/event-stream" },
  })
}

function onCall(answer: () => Response): ServerOptions {
  return {
    intercept: (method) => (method === "tools/call" ? answer() : undefined),
  }
}

describe("a response", () => {
  it("is read from JSON", async () => {
    const { client } = connect()
    expect((await call(client)).content).toBe(wideText)
  })

  it.each([
    [1, "\n"],
    [1, "\r\n"],
    [1, "\r"],
    [2, "\r\n"],
    [3, "\r\n"],
    [7, "\n"],
    [100_000, "\r\n"],
  ])(
    "is read from an event stream in chunks of %d bytes with line end %j",
    async (size, lineEnd) => {
      const { client } = connect({
        sse: true,
        reshape: rechunked(size, lineEnd),
      })
      expect((await call(client)).content).toBe(wideText)
    }
  )

  it("fails at once with a retryable error when it ends without an answer", async () => {
    for (const answer of [
      () => eventStream('data: {"jsonrpc":"2.0"'),
      () => eventStream('data: {"id":"other","result":{}}\n\n'),
      () => new Response(null, { status: 202 }),
    ]) {
      const { client } = connect(onCall(answer))
      const error = await failure(call(client))
      expect(error).toMatchObject({ code: connectionClosed })
      expect(isRetryable(error)).toBe(true)
    }
  })

  it("is refused when it is neither JSON nor an event stream", async () => {
    const { client } = connect(
      onCall(
        () => new Response("<p>", { headers: { "content-type": "text/html" } })
      )
    )
    const error = await failure(call(client))
    expect(error).toBeInstanceOf(McpHttpError)
    expect(isRetryable(error)).toBe(false)
  })
})

describe("messageData", () => {
  async function read(text: string): Promise<string[]> {
    const stream = chunksOf(new TextEncoder().encode(text), 1)
    return Array.fromAsync(messageData(stream))
  }

  it("joins data lines and leaves out comments, other events and empty ones", async () => {
    expect(
      await read(
        "\uFEFF: hi\n\nid: 1\nretry: 5\ndata\n\nevent: other\ndata: no\n\n" +
          "event: message\ndata: a\ndata:b\ndata:  c\n\ndata: last\n\n"
      )
    ).toEqual(["a\nb\n c", "last"])
  })

  it("leaves out an event the stream cut off", async () => {
    expect(await read("data: a\n\ndata: b\n")).toEqual(["a"])
  })
})

describe("listing tools", () => {
  it("follows the cursor through every page", async () => {
    const inputSchema = {
      type: "object" as const,
      required: ["a"],
      additionalProperties: false,
    }
    const outputSchema = { type: "object" as const }
    const { client } = connect({
      toolPages: [
        [{ name: "a", inputSchema }],
        [{ name: "b", inputSchema, outputSchema }],
        [
          { name: "c", inputSchema, annotations: { readOnlyHint: false } },
          { name: "d", inputSchema },
        ],
      ],
    })
    expect(await client.listTools(5_000)).toEqual([
      { name: "a", description: "", inputSchema },
      { name: "b", description: "", inputSchema, outputSchema },
      { name: "c", description: "", inputSchema, readOnly: false },
      { name: "d", description: "", inputSchema },
    ])
  })
})

describe("a failed call", () => {
  it("returns a tool's error result", async () => {
    const { client } = connect({}, () => ({
      text: "bad",
      isError: true,
      structured: { code: "x" },
    }))
    expect(await call(client)).toMatchObject({
      content: "bad",
      isError: true,
      structured: { code: "x" },
    })
  })

  it("carries the code of a JSON-RPC error and is not retried", async () => {
    const { client } = connect({}, () => {
      throw new RpcError(-32602, "no such tool")
    })
    const error = await failure(call(client))
    expect(error).toBeInstanceOf(McpError)
    expect(error).toMatchObject({ code: -32602 })
    expect(isRetryable(error)).toBe(false)
  })

  it("takes a JSON-RPC error without an id as the answer", async () => {
    const { client } = connect(
      onCall(() =>
        Response.json({
          jsonrpc: "2.0",
          id: null,
          error: { code: -32600, message: "in use" },
        })
      )
    )
    expect(await failure(call(client))).toMatchObject({ code: -32600 })
  })

  it.each([
    [307, false],
    [401, false],
    [409, false],
    [413, false],
    [429, true],
    [503, true],
  ])("carries HTTP status %d, retryable: %p", async (status, retryable) => {
    const { client } = connect(
      onCall(
        () => new Response("no", { status, headers: { location: "/other" } })
      )
    )
    const error = await failure(call(client))
    expect(error).toBeInstanceOf(McpHttpError)
    expect(error).toMatchObject({ status })
    expect(isRetryable(error)).toBe(retryable)
  })
})

describe("a session", () => {
  it("sends the server's session id and the agreed version after it opens", async () => {
    const { server, client } = connect({ sessions: true })
    await call(client)
    const session = server.requests[1]?.session
    expect(session).toBeString()
    expect(server.requests).toEqual([
      { method: "initialize", session: null, version: null },
      {
        method: "notifications/initialized",
        session: session!,
        version: "2025-11-25",
      },
      { method: "tools/call", session: session!, version: "2025-11-25" },
    ])
  })

  it("opens again after it expired", async () => {
    const { server, client } = connect({ sessions: true })
    await call(client)
    server.expireSessions()
    const error = await failure(call(client))
    expect(error).toMatchObject({ status: 404 })
    expect(isRetryable(error)).toBe(true)
    expect((await call(client)).content).toBe(wideText)
    const opened = server.requests.filter((r) => r.method === "initialize")
    expect(opened).toHaveLength(2)
  })

  it("does not open with a server that answers an unknown version", async () => {
    const { client } = connect({
      reshape: async (response) =>
        new Response(
          (await response.text()).replaceAll("2025-11-25", "1999-01-01"),
          response
        ),
    })
    expect(String(await failure(call(client)))).toContain("no MCP version")
  })
})

describe("stopping a call", () => {
  function slow() {
    const release = Promise.withResolvers<ToolAnswer>()
    const connected = connect({}, (name) =>
      name === "slow" ? release.promise : { text: "fast" }
    )
    return { ...connected, release }
  }

  async function disconnected(server: FakeServer): Promise<void> {
    while (server.disconnected.length === 0) {
      await Bun.sleep(1)
    }
  }

  it("ends the request when the caller aborts and keeps the connection", async () => {
    const { server, client } = slow()
    const controller = new AbortController()
    const stopped = failure(call(client, 5_000, controller.signal, "slow"))
    while (server.calls.length === 0) {
      await Bun.sleep(1)
    }
    const reason = new Error("the run ended")
    controller.abort(reason)
    expect(await stopped).toBe(reason)
    await disconnected(server)
    expect(server.disconnected).toEqual(["tools/call"])
    expect((await call(client)).content).toBe("fast")
    expect(
      server.requests.filter((r) => r.method === "initialize")
    ).toHaveLength(1)
  })

  it("ends the request at its timeout and reconnects after three", async () => {
    const { server, client } = slow()
    for (let i = 0; i < 3; i++) {
      const error = await failure(call(client, 30, undefined, "slow"))
      expect(error).toMatchObject({ code: requestTimeout })
      expect(isRetryable(error)).toBe(true)
    }
    await disconnected(server)
    expect((await call(client)).content).toBe("fast")
    expect(
      server.requests.filter((r) => r.method === "initialize")
    ).toHaveLength(2)
  })

  it("stops while an event stream is open", async () => {
    const { client } = connect(
      onCall(
        () =>
          new Response(
            new ReadableStream({
              start(controller) {
                controller.enqueue(new TextEncoder().encode(": open\n\n"))
              },
            }),
            { headers: { "content-type": "text/event-stream" } }
          )
      )
    )
    expect(await failure(call(client, 50))).toMatchObject({
      code: requestTimeout,
    })
  })

  it("fails the calls in flight when the client closes", async () => {
    const { server, client } = slow()
    const stopped = failure(call(client, 5_000, undefined, "slow"))
    while (server.calls.length === 0) {
      await Bun.sleep(1)
    }
    await client.close()
    expect(await stopped).toMatchObject({ code: connectionClosed })
  })
})
