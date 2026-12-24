import { z } from "zod"
import {
  McpError,
  McpHttpError,
  connectionClosed,
  requestTimeout,
} from "./errors"
import { messageData } from "./sse"

const protocolVersions = ["2025-11-25", "2025-06-18", "2025-03-26"] as const
const openTimeoutMs = 60_000

const rpcId = z.union([z.string(), z.number()])

const rpcMessage = z.union([
  z.object({ method: z.string() }),
  z.object({ id: rpcId, result: z.looseObject({}) }),
  z.object({
    id: rpcId.nullish(),
    error: z.object({ code: z.number(), message: z.string() }),
  }),
])

const initializeResult = z.object({ protocolVersion: z.string() })

const objectSchema = z
  .object({
    type: z.literal("object"),
    properties: z.record(z.string(), z.unknown()).optional(),
    required: z.array(z.string()).optional(),
  })
  .catchall(z.unknown())

const toolsPage = z.object({
  tools: z.array(
    z.object({
      name: z.string(),
      description: z.string().optional(),
      inputSchema: objectSchema,
      outputSchema: objectSchema.optional(),
      annotations: z
        .object({ readOnlyHint: z.boolean().optional() })
        .optional(),
    })
  ),
  nextCursor: z.string().optional(),
})

const toolResult = z.object({
  content: z.array(z.looseObject({ type: z.string() })).default([]),
  structuredContent: z.record(z.string(), z.unknown()).optional(),
  isError: z.boolean().optional(),
  _meta: z.record(z.string(), z.unknown()).optional(),
})

type ToolsPage = z.output<typeof toolsPage>
type ToolResult = z.output<typeof toolResult>

type CallOptions = {
  timeoutMs: number
  signal?: AbortSignal | undefined
}

async function* messagesIn(response: Response): AsyncGenerator {
  const type = response.headers.get("content-type") ?? "none"
  const mediaType = type.split(";", 1)[0]?.trim().toLowerCase()
  if (response.status === 202 || response.body === null) {
    return
  }
  if (mediaType === "application/json") {
    yield await response.json()
  } else if (mediaType === "text/event-stream") {
    for await (const data of messageData(response.body)) {
      yield JSON.parse(data)
    }
  } else {
    await response.body.cancel()
    throw new McpHttpError(response.status, `unexpected content type ${type}`)
  }
}

async function resultFor(id: string, response: Response): Promise<unknown> {
  for await (const received of messagesIn(response)) {
    const message = rpcMessage.parse(received)
    if ("error" in message && (message.id ?? id) === id) {
      throw new McpError(message.error.code, message.error.message)
    }
    if ("result" in message && message.id === id) {
      return message.result
    }
  }
  throw new McpError(connectionClosed, "the response ended without an answer")
}

export class McpSession {
  private readonly url: URL
  private readonly headers: Record<string, string>
  private readonly inFlight = new Set<AbortController>()

  private constructor(url: URL, token: string) {
    this.url = url
    this.headers = {
      accept: "application/json, text/event-stream",
      authorization: `Bearer ${token}`,
      "content-type": "application/json",
    }
  }

  static async open(
    url: URL,
    token: string,
    clientInfo: { name: string; version: string }
  ): Promise<McpSession> {
    const session = new McpSession(url, token)
    const answer = await session.request(
      "initialize",
      { protocolVersion: protocolVersions[0], capabilities: {}, clientInfo },
      initializeResult,
      { timeoutMs: openTimeoutMs }
    )
    const agreed = protocolVersions.find((v) => v === answer.protocolVersion)
    if (agreed === undefined) {
      throw new Error("the server speaks no MCP version this client knows")
    }
    session.headers["mcp-protocol-version"] = agreed
    await session.within({ timeoutMs: openTimeoutMs }, async (stop) => {
      const response = await session.post(
        { method: "notifications/initialized" },
        stop
      )
      await response.body?.cancel()
    })
    return session
  }

  listTools(
    cursor: string | undefined,
    options: CallOptions
  ): Promise<ToolsPage> {
    const params = cursor === undefined ? {} : { cursor }
    return this.request("tools/list", params, toolsPage, options)
  }

  callTool(
    params: {
      name: string
      arguments: Record<string, unknown>
      _meta?: Record<string, unknown>
    },
    options: CallOptions
  ): Promise<ToolResult> {
    return this.request("tools/call", params, toolResult, options)
  }

  close(): void {
    for (const request of this.inFlight) {
      request.abort(new McpError(connectionClosed, "connection closed"))
    }
  }

  private request<S extends z.ZodType>(
    method: string,
    params: Record<string, unknown>,
    answer: S,
    options: CallOptions
  ): Promise<z.output<S>> {
    return this.within(options, async (stop) => {
      const id = crypto.randomUUID()
      const response = await this.post({ id, method, params }, stop)
      const sessionId = response.headers.get("mcp-session-id")
      if (method === "initialize" && sessionId !== null) {
        this.headers["mcp-session-id"] = sessionId
      }
      return answer.parse(await resultFor(id, response))
    })
  }

  private async post(
    message: Record<string, unknown>,
    stop: AbortSignal
  ): Promise<Response> {
    const response = await fetch(this.url, {
      method: "POST",
      headers: this.headers,
      body: JSON.stringify({ jsonrpc: "2.0", ...message }),
      redirect: "manual",
      signal: stop,
    })
    if (!response.ok) {
      throw new McpHttpError(
        response.status,
        await response.text().catch(() => "")
      )
    }
    return response
  }

  private async within<T>(
    { timeoutMs, signal }: CallOptions,
    work: (stop: AbortSignal) => Promise<T>
  ): Promise<T> {
    signal?.throwIfAborted()
    const request = new AbortController()
    const onAbort = () => {
      request.abort(signal?.reason)
    }
    const timer = setTimeout(() => {
      request.abort(new McpError(requestTimeout, "request timed out"))
    }, timeoutMs)
    signal?.addEventListener("abort", onAbort, { once: true })
    this.inFlight.add(request)
    try {
      return await work(request.signal)
    } catch (error) {
      request.signal.throwIfAborted()
      throw error
    } finally {
      clearTimeout(timer)
      signal?.removeEventListener("abort", onAbort)
      this.inFlight.delete(request)
    }
  }
}
