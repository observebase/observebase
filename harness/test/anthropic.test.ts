import { describe, expect, it } from "bun:test"
import type { LanguageModelV4Message } from "@ai-sdk/provider"
import {
  anthropicBaseUrl,
  anthropicUsageOf,
  createAnthropicSession,
  withCacheBreakpoint,
} from "../src/session/anthropic"
import { CallError } from "../src/session/types"
import {
  type Recorded,
  fakeFetch,
  freshEnv,
  io,
  jsonError,
  result,
  settings,
  sse,
  start,
} from "./sdk"

function answer(
  blocks: Array<
    | { text: string }
    | { tool: { id: string; name: string; input: Record<string, unknown> } }
  >,
  stop = "end_turn",
  usage: Record<string, number> = { input_tokens: 12 }
): Response {
  const events: unknown[] = [
    {
      type: "message_start",
      message: {
        id: "msg_1",
        type: "message",
        role: "assistant",
        model: "claude-test",
        content: [],
        stop_reason: null,
        stop_sequence: null,
        usage: { output_tokens: 0, ...usage },
      },
    },
  ]
  for (const [index, block] of blocks.entries()) {
    if ("text" in block) {
      events.push(
        {
          type: "content_block_start",
          index,
          content_block: { type: "text", text: "" },
        },
        {
          type: "content_block_delta",
          index,
          delta: { type: "text_delta", text: block.text },
        }
      )
    } else {
      events.push(
        {
          type: "content_block_start",
          index,
          content_block: {
            type: "tool_use",
            id: block.tool.id,
            name: block.tool.name,
            input: {},
          },
        },
        {
          type: "content_block_delta",
          index,
          delta: {
            type: "input_json_delta",
            partial_json: JSON.stringify(block.tool.input),
          },
        }
      )
    }
    events.push({ type: "content_block_stop", index })
  }
  events.push(
    {
      type: "message_delta",
      delta: { stop_reason: stop, stop_sequence: null },
      usage: { output_tokens: 3 },
    },
    { type: "message_stop" }
  )
  return sse(events)
}

function session(
  respond: (request: Recorded, nth: number) => Response,
  overrides: Parameters<typeof settings>[0] = {}
) {
  const fake = fakeFetch(respond)
  const env = freshEnv()
  const s = createAnthropicSession(
    settings(overrides),
    start(),
    new AbortController().signal,
    { fetch: fake.fetch, env }
  )
  return { session: s, requests: fake.requests, env }
}

function body(request: Recorded | undefined): Record<string, unknown> {
  const value = request?.body
  if (typeof value !== "object" || value === null) {
    throw new Error("the request had no JSON body")
  }
  return value as Record<string, unknown>
}

describe("the Anthropic session", () => {
  it("sends the messages API request with the key, the effort and cache breakpoints", async () => {
    const { session: s, requests } = session(() => answer([{ text: "hi" }]), {
      base_url: "https://proxy.example/anthropic//",
    })
    await s.next(undefined, io())
    const [request] = requests
    expect(request?.url).toBe("https://proxy.example/anthropic/v1/messages")
    expect(request?.headers.get("x-api-key")).toBe("sk-test-secret")
    expect(body(request)).toMatchObject({
      model: "claude-test",
      max_tokens: 16000,
      stream: true,
      system: [
        {
          type: "text",
          text: "the system text",
          cache_control: { type: "ephemeral" },
        },
      ],
      messages: [
        {
          role: "user",
          content: [
            {
              type: "text",
              text: "the first user message",
              cache_control: { type: "ephemeral" },
            },
          ],
        },
      ],
    })
  })

  it("makes exactly one HTTP request per attempt and waits as the provider asks", async () => {
    const {
      session: s,
      requests,
      env,
    } = session((_request, nth) =>
      nth < 2
        ? jsonError(
            529,
            { type: "error", error: { type: "overloaded_error" } },
            { "retry-after": "3" }
          )
        : answer([{ text: "hi" }])
    )
    const done = await s.next(undefined, io())
    expect(requests).toHaveLength(3)
    expect(env.waits).toEqual([3000, 3000])
    expect(done.attempts).toBe(3)
  })

  it("reports a refused request with its request id and keeps the provider message out by default", async () => {
    const { session: s, requests } = session(() =>
      jsonError(
        400,
        {
          type: "error",
          error: {
            type: "invalid_request_error",
            message: "prompt mentions sk-test-secret",
          },
        },
        { "request-id": "req_abc" }
      )
    )
    const error: unknown = await s
      .next(undefined, io())
      .catch((e: unknown) => e)
    expect(requests).toHaveLength(1)
    expect(error).toBeInstanceOf(CallError)
    expect(error).toMatchObject({
      failure: "provider_error",
      status: 400,
      type: "invalid_request_error",
      requestId: "req_abc",
      providerMessage: "",
    })
    expect(String(error)).not.toContain("sk-test-secret")
  })

  it("classifies 429 as rate limited", async () => {
    const { session: s } = session(() =>
      jsonError(429, { type: "error", error: { type: "rate_limit_error" } })
    )
    const error: unknown = await s
      .next(undefined, io())
      .catch((e: unknown) => e)
    expect(error).toMatchObject({ failure: "rate_limited", status: 429 })
  })

  it.each([
    [
      401,
      {
        type: "error",
        error: {
          type: "authentication_error",
          message: "invalid x-api-key sk-test-secret",
        },
        request_id: "req_auth",
      },
    ],
    [
      403,
      {
        type: "error",
        error: {
          type: "permission_error",
          message: "sk-test-secret may not use this resource",
        },
      },
    ],
  ])(
    "classifies %d as a refused key, makes one request and never carries the key",
    async (status, payload) => {
      const { session: s, requests } = session(() => jsonError(status, payload))
      const error: unknown = await s
        .next(undefined, io())
        .catch((e: unknown) => e)
      expect(requests).toHaveLength(1)
      expect(error).toMatchObject({ failure: "provider_auth", status })
      expect(JSON.stringify(error)).not.toContain("sk-test-secret")
      expect(String(error)).not.toContain("sk-test-secret")
      expect((error as CallError).providerMessage).toBe("")
    }
  )

  it("reads tool calls and counts cached tokens apart from fresh input", async () => {
    const { session: s, requests } = session((_request, nth) =>
      nth === 0
        ? answer(
            [{ tool: { id: "toolu_1", name: "list", input: { q: "a" } } }],
            "tool_use",
            {
              input_tokens: 5,
              cache_read_input_tokens: 100,
              cache_creation_input_tokens: 20,
            }
          )
        : answer([{ text: "done" }])
    )
    const first = await s.next(undefined, io())
    expect(first.turn).toEqual({
      text: "",
      toolCalls: [{ id: "toolu_1", name: "list", input: '{"q":"a"}' }],
      stop: "tool_use",
      usage: {
        inputTokens: 5,
        outputTokens: 3,
        cacheReadTokens: 100,
        cacheWriteTokens: 20,
        calls: 1,
      },
    })
    await s.next([result("toolu_1", "rows")], io())
    expect(body(requests[1])["messages"]).toEqual([
      {
        role: "user",
        content: [{ type: "text", text: "the first user message" }],
      },
      {
        role: "assistant",
        content: [
          { type: "tool_use", id: "toolu_1", name: "list", input: { q: "a" } },
        ],
      },
      {
        role: "user",
        content: [
          {
            type: "tool_result",
            tool_use_id: "toolu_1",
            content: "rows",
            cache_control: { type: "ephemeral" },
          },
        ],
      },
    ])
  })
})

describe("Anthropic helpers", () => {
  it.each([
    ["", "https://api.anthropic.com/v1"],
    ["http://localhost:9000/", "http://localhost:9000/v1"],
  ])("builds the base URL from %j", (base, want) => {
    expect(anthropicBaseUrl(base)).toBe(want)
  })

  it.each([
    [
      {
        type: "message_start",
        message: { usage: { input_tokens: 3, cache_read_input_tokens: 1 } },
      },
      { inputTokens: 3, cacheReadTokens: 1 },
    ],
    [
      {
        type: "message_delta",
        usage: { output_tokens: 9, cache_creation_input_tokens: null },
      },
      { outputTokens: 9 },
    ],
    [{ type: "message_delta", usage: { output_tokens: -1 } }, {}],
    [{ type: "ping" }, {}],
  ])("reads usage from the raw chunk %j", (raw, want) => {
    expect(anthropicUsageOf(raw)).toEqual(want)
  })

  const image = {
    type: "file" as const,
    mediaType: "image/png",
    data: { type: "url" as const, url: new URL("https://x/y.png") },
  }
  const ephemeral = { anthropic: { cacheControl: { type: "ephemeral" } } }

  it.each<[string, LanguageModelV4Message[], LanguageModelV4Message[]]>([
    ["no messages", [], []],
    [
      "a last assistant message",
      [{ role: "assistant", content: [{ type: "text", text: "x" }] }],
      [{ role: "assistant", content: [{ type: "text", text: "x" }] }],
    ],
    [
      "a user message whose last part is not text",
      [
        {
          role: "user",
          content: [image],
        },
      ],
      [
        {
          role: "user",
          content: [image],
        },
      ],
    ],
    [
      "a tool message",
      [
        {
          role: "tool",
          content: [
            {
              type: "tool-result",
              toolCallId: "a",
              toolName: "t",
              output: { type: "text", value: "v" },
            },
          ],
        },
      ],
      [
        {
          role: "tool",
          content: [
            {
              type: "tool-result",
              toolCallId: "a",
              toolName: "t",
              output: { type: "text", value: "v" },
              providerOptions: ephemeral,
            },
          ],
        },
      ],
    ],
  ])("places the cache breakpoint for %s", (_name, messages, want) => {
    expect(withCacheBreakpoint(messages)).toEqual(want)
  })
})
