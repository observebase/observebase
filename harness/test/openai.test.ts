import { afterEach, beforeEach, describe, expect, it, spyOn } from "bun:test"
import { createOpenAISession, openaiUsageOf } from "../src/session/openai"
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

type Delta = Record<string, unknown>

function chunk(delta: Delta, finish: string | null = null): unknown {
  return {
    id: "c",
    object: "chat.completion.chunk",
    created: 0,
    model: "gpt-test",
    choices: [{ index: 0, delta, finish_reason: finish }],
  }
}

function completion(
  deltas: Delta[],
  finish: string,
  usage: Record<string, unknown> = { prompt_tokens: 10, completion_tokens: 2 }
): Response {
  return sse(
    [
      ...deltas.map((delta) => chunk(delta)),
      chunk({}, finish),
      {
        id: "c",
        object: "chat.completion.chunk",
        created: 0,
        model: "gpt-test",
        choices: [],
        usage,
      },
    ],
    true
  )
}

function toolDelta(id: string, name: string, args: string): Delta {
  return {
    tool_calls: [
      { index: 0, id, type: "function", function: { name, arguments: args } },
    ],
  }
}

function session(
  respond: (request: Recorded, nth: number) => Response,
  overrides: Parameters<typeof settings>[0] = {}
) {
  const fake = fakeFetch(respond)
  const s = createOpenAISession(
    settings({
      provider: "openai",
      model: "gpt-test",
      base_url: "http://llm.local/v1",
      effort: "high",
      ...overrides,
    }),
    start(),
    new AbortController().signal,
    { fetch: fake.fetch, env: freshEnv() }
  )
  return { session: s, requests: fake.requests }
}

function body(request: Recorded | undefined): Record<string, unknown> {
  const value = request?.body
  if (typeof value !== "object" || value === null) {
    throw new Error("the request had no JSON body")
  }
  return value as Record<string, unknown>
}

let logged: string[] = []
let restoreStderr = () => {}

beforeEach(() => {
  logged = []
  const spy = spyOn(process.stderr, "write").mockImplementation((line) => {
    logged.push(String(line))
    return true
  })
  restoreStderr = () => {
    spy.mockRestore()
  }
})

afterEach(() => {
  restoreStderr()
})

describe("the OpenAI-compatible session", () => {
  it("sends max_completion_tokens, the effort and the system text", async () => {
    const { session: s, requests } = session(() =>
      completion([{ content: "hi" }], "stop")
    )
    await s.next(undefined, io())
    const [request] = requests
    expect(request?.url).toBe("http://llm.local/v1/chat/completions")
    expect(request?.headers.get("authorization")).toBe("Bearer sk-test-secret")
    const sent = body(request)
    expect(sent).toMatchObject({
      model: "gpt-test",
      max_completion_tokens: 16000,
      reasoning_effort: "high",
      messages: [
        { role: "system", content: "the system text" },
        { role: "user", content: "the first user message" },
      ],
    })
    expect(sent).not.toHaveProperty("max_tokens")
  })

  it("sends no authorization header without a key", async () => {
    const { session: s, requests } = session(
      () => completion([{ content: "hi" }], "stop"),
      { api_key: "" }
    )
    await s.next(undefined, io())
    expect(requests[0]?.headers.has("authorization")).toBe(false)
  })

  it("counts cached prompt tokens apart from fresh input", async () => {
    const { session: s } = session(() =>
      completion([{ content: "hi" }], "stop", {
        prompt_tokens: 100,
        completion_tokens: 7,
        prompt_tokens_details: { cached_tokens: 30 },
      })
    )
    const { turn } = await s.next(undefined, io())
    expect(turn.usage).toEqual({
      inputTokens: 70,
      outputTokens: 7,
      cacheReadTokens: 30,
      cacheWriteTokens: 0,
      calls: 1,
    })
  })

  it.each([
    ["stop", [{ content: "x" }], "end_turn"],
    ["tool_calls", [{ content: "x" }], "end_turn"],
    ["tool_calls", [toolDelta("call_1", "list", "{}")], "tool_use"],
    ["length", [toolDelta("call_1", "list", "{}")], "max_tokens"],
    ["content_filter", [{ content: "x" }], "refusal"],
    ["stop", [{ refusal: "I can't help with that" }], "refusal"],
  ])("maps a %s finish with %j to %s", async (finish, deltas, stop) => {
    const { session: s } = session(() => completion(deltas, finish))
    expect<string>((await s.next(undefined, io())).turn.stop).toBe(stop)
  })

  it.each([
    ["eos", '"finish_reason":"eos"'],
    ["two words", '"provider":"openai"}'],
  ])(
    "treats the unknown finish %j as the end of the turn and logs it only as a plain token",
    async (finish, logLine) => {
      const { session: s } = session(() =>
        completion([{ content: "x" }], finish)
      )
      expect((await s.next(undefined, io())).turn.stop).toBe("end_turn")
      const line = logged.find((l) => l.includes("treated as end of turn"))
      expect(line).toContain(logLine)
    }
  )

  it("reads tool calls after a partial refusal and labels error results it sends back", async () => {
    const { session: s, requests } = session((_request, nth) =>
      nth === 0
        ? completion(
            [{ refusal: "partly" }, toolDelta("call_1", "list", '{"q":"a"}')],
            "tool_calls"
          )
        : completion([{ content: "ok" }], "stop")
    )
    const first = await s.next(undefined, io())
    expect(first.turn.toolCalls).toEqual([
      { id: "call_1", name: "list", input: '{"q":"a"}' },
    ])
    await s.next([result("call_1", "nope", { isError: true })], io())
    const messages = body(requests[1])["messages"]
    expect(messages).toContainEqual({
      role: "tool",
      tool_call_id: "call_1",
      content: "ERROR: nope",
    })
  })
})

describe("the OpenAI-compatible session when the stream carries an error", () => {
  it.each([
    [400, 400, 1],
    ["503", 503, 4],
  ])(
    "takes the status from code %p and retries only what can succeed",
    async (code, status, attempts) => {
      const { session: s, requests } = session(() =>
        sse([{ error: { message: "no", type: "BadRequestError", code } }])
      )
      const error: unknown = await s
        .next(undefined, io())
        .catch((e: unknown) => e)
      expect(error).toMatchObject({ failure: "provider_error", status })
      expect(requests).toHaveLength(attempts)
    }
  )
})

describe("the OpenAI-compatible session when the key is refused", () => {
  it.each([
    [
      401,
      {
        error: {
          message: "Incorrect API key provided: sk-test-secret.",
          type: "invalid_request_error",
          param: null,
          code: "invalid_api_key",
        },
      },
    ],
    [
      403,
      {
        error: {
          message: "sk-test-secret has no access",
          type: "invalid_request_error",
          code: "permission_denied",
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
      expect(logged.join("")).not.toContain("sk-test-secret")
    }
  )
})

describe("openaiUsageOf", () => {
  it.each([
    [
      { usage: { prompt_tokens: 10, completion_tokens: 4 } },
      { inputTokens: 10, outputTokens: 4, cacheReadTokens: 0 },
    ],
    [
      {
        usage: {
          prompt_tokens: 10,
          completion_tokens: null,
          prompt_tokens_details: { cached_tokens: 12 },
        },
      },
      { inputTokens: 0, cacheReadTokens: 12 },
    ],
    [{ usage: null }, {}],
    [{ choices: [] }, {}],
  ])("reads %j", (raw, want) => {
    expect(openaiUsageOf(raw)).toEqual(want)
  })
})
