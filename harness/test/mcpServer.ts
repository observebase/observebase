import { McpServer } from "@modelcontextprotocol/sdk/server/mcp.js"
import { WebStandardStreamableHTTPServerTransport } from "@modelcontextprotocol/sdk/server/webStandardStreamableHttp.js"
import {
  CallToolRequestSchema,
  ListToolsRequestSchema,
  type Tool,
} from "@modelcontextprotocol/sdk/types.js"
import { ToolError } from "../src/protocol"
import { checkClaimInput, claimTools } from "./claimSchemas"

export type SeenCall = {
  name: string
  args: unknown
  meta: Record<string, unknown> | undefined
  authorization: string | null
}

export type ToolAnswer = {
  text: string
  structured?: Record<string, unknown>
  isError?: boolean
  meta?: Record<string, unknown>
}

export type SeenRequest = {
  method: string
  session: string | null
  version: string | null
}

export type ServerOptions = {
  port?: number
  sse?: boolean
  sessions?: boolean
  toolPages?: Tool[][]
  intercept?: (method: string) => Response | undefined
  reshape?: (response: Response) => Response | Promise<Response>
}

export type FakeServer = {
  url: URL
  port: number
  calls: SeenCall[]
  requests: SeenRequest[]
  disconnected: string[]
  expireSessions: () => void
  stop: () => void
}

const lintQuery: Tool = {
  name: "lint_query",
  description: "Checks a query.",
  inputSchema: { type: "object", properties: {} },
  annotations: { readOnlyHint: true },
}

async function methodOf(request: Request): Promise<string> {
  if (request.method !== "POST") {
    return request.method
  }
  const body = (await request.clone().json()) as { method: string }
  return body.method
}

export function startMcpServer(
  token: string,
  answer: (call: SeenCall) => ToolAnswer | Promise<ToolAnswer>,
  options: ServerOptions = {}
): FakeServer {
  const calls: SeenCall[] = []
  const requests: SeenRequest[] = []
  const disconnected: string[] = []
  const sessions = new Map<string, WebStandardStreamableHTTPServerTransport>()
  const toolPages = options.toolPages ?? [[lintQuery]]
  const server = Bun.serve({
    port: options.port ?? 0,
    async fetch(request) {
      const method = await methodOf(request)
      const session = request.headers.get("mcp-session-id")
      const version = request.headers.get("mcp-protocol-version")
      requests.push({ method, session, version })
      request.signal.addEventListener("abort", () => {
        disconnected.push(method)
      })
      const authorization = request.headers.get("authorization")
      if (authorization !== `Bearer ${token}`) {
        return new Response("unauthorized", { status: 401 })
      }
      const intercepted = options.intercept?.(method)
      if (intercepted !== undefined) {
        return intercepted
      }
      const reshape = options.reshape ?? ((response) => response)
      const known = sessions.get(session ?? "")
      if (known !== undefined) {
        return reshape(await known.handleRequest(request))
      }
      if (session !== null) {
        return new Response("session not found", { status: 404 })
      }
      const mcp = new McpServer(
        { name: "fake", version: "0" },
        { capabilities: { tools: {} } }
      ).server
      mcp.setRequestHandler(ListToolsRequestSchema, (list) => {
        const page = Number(list.params?.cursor ?? 0)
        return {
          tools: toolPages[page] ?? [],
          ...(page + 1 < toolPages.length
            ? { nextCursor: String(page + 1) }
            : {}),
        }
      })
      mcp.setRequestHandler(CallToolRequestSchema, async (call) => {
        const seen: SeenCall = {
          name: call.params.name,
          args: call.params.arguments,
          meta: call.params._meta,
          authorization,
        }
        calls.push(seen)
        const refusal = contractRefusal(seen)
        if (refusal !== undefined) {
          return {
            content: [{ type: "text" as const, text: refusal }],
            isError: true,
          }
        }
        const reply = await answer(seen)
        return {
          content: [{ type: "text" as const, text: reply.text }],
          ...(reply.structured === undefined
            ? {}
            : { structuredContent: reply.structured }),
          ...(reply.isError === undefined ? {} : { isError: reply.isError }),
          ...(reply.meta === undefined ? {} : { _meta: reply.meta }),
        }
      })
      const transport = new WebStandardStreamableHTTPServerTransport({
        enableJsonResponse: options.sse !== true,
        ...(options.sessions === true
          ? {
              sessionIdGenerator: () => crypto.randomUUID(),
              onsessioninitialized: (id: string) => {
                sessions.set(id, transport)
              },
            }
          : {}),
      })
      await mcp.connect(transport)
      return reshape(await transport.handleRequest(request))
    },
  })
  return {
    url: new URL(`http://127.0.0.1:${server.port}/mcp`),
    port: server.port ?? 0,
    calls,
    requests,
    disconnected,
    expireSessions: () => {
      sessions.clear()
    },
    stop: () => void server.stop(true),
  }
}

function contractRefusal(call: SeenCall): string | undefined {
  if (!claimTools.has(call.name)) {
    return undefined
  }
  try {
    checkClaimInput(call.name, call.args ?? {})
  } catch (error) {
    if (error instanceof ToolError) {
      return JSON.stringify({ code: error.code, message: error.message })
    }
    throw error
  }
  return undefined
}
