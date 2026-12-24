import { describe, expect, it } from "bun:test"
import { APICallError } from "@ai-sdk/provider"
import { createAnthropicSession } from "../src/session/anthropic"
import { createOpenAISession } from "../src/session/openai"
import { prunedResult } from "../src/session/mechanics/compact"
import { CallError, SessionError, type Session } from "../src/session/types"
import {
  type Doer,
  type ModelTurn,
  FakeModel,
  type Part,
  freshEnv,
  io,
  modelTurn,
  result,
  settings,
  start,
  stream,
} from "./sdk"

type Step = ModelTurn | Error | Doer

const call = (id: string, name = "list", input = '{"q":"a"}') => ({
  id,
  name,
  input,
})

function mock(steps: Step[]): FakeModel {
  let n = 0
  return new FakeModel((options) => {
    const step = steps[n++]
    if (step === undefined) {
      throw new Error("the fake model has no more turns")
    }
    if (step instanceof Error) {
      throw step
    }
    if (typeof step === "function") {
      return step(options)
    }
    return Promise.resolve(modelTurn(step))
  })
}

function anthropic(
  steps: Step[],
  overrides: Parameters<typeof settings>[0] = {},
  startOverrides: Parameters<typeof start>[0] = {}
) {
  const model = mock(steps)
  const env = freshEnv()
  const session = createAnthropicSession(
    settings(overrides),
    start(startOverrides),
    new AbortController().signal,
    { model, env }
  )
  return { model, env, session }
}

function openai(
  steps: Step[],
  startOverrides: Parameters<typeof start>[0] = {}
) {
  const model = mock(steps)
  const session = createOpenAISession(
    settings({ provider: "openai", effort: "" }),
    start(startOverrides),
    new AbortController().signal,
    { model, env: freshEnv() }
  )
  return { model, session }
}

function overloaded(): APICallError {
  return new APICallError({
    message: "Overloaded",
    url: "https://api.anthropic.com/v1/messages",
    requestBodyValues: {},
    statusCode: 529,
    responseHeaders: { "request-id": "req_1" },
    responseBody: JSON.stringify({
      error: { type: "overloaded_error", message: "Overloaded" },
    }),
    isRetryable: true,
  })
}

function sent(model: FakeModel, nth: number) {
  const options = model.doStreamCalls[nth]
  if (options === undefined) {
    throw new Error(`no model call ${nth}`)
  }
  return options
}

function messages(model: FakeModel, nth: number) {
  return sent(model, nth).prompt.filter((m) => m.role !== "system")
}

function partsOf(model: FakeModel, nth: number, role: string) {
  return messages(model, nth)
    .filter((m) => m.role === role)
    .map((m) => m.content)
}

function toolOutputs(model: FakeModel, nth: number): unknown[] {
  return partsOf(model, nth, "tool")
    .flat()
    .map((part) => (part.type === "tool-result" ? part.output : undefined))
}

function brokenAfter(parts: Part[]): Doer {
  return () =>
    Promise.resolve({
      stream: new ReadableStream<Part>({
        start(controller) {
          for (const part of parts) {
            controller.enqueue(part)
          }
        },
        pull(controller) {
          controller.error(new TypeError("socket closed"))
        },
      }),
    })
}

async function failure(promise: Promise<unknown>): Promise<CallError> {
  const error: unknown = await promise.then(
    () => undefined,
    (e: unknown) => e
  )
  if (!(error instanceof CallError)) {
    throw new Error(`expected a CallError, got ${String(error)}`)
  }
  return error
}

async function turns(session: Session, ids: string[][]): Promise<void> {
  let results
  for (const answered of ids) {
    await session.next(results, io())
    results = answered.map((id) => result(id))
  }
}

describe("a model session", () => {
  it("raises the effort on the first call before a build save and halves max tokens after it", async () => {
    const { model, session } = anthropic([
      { raw: "tool_use", calls: [call("c1")] },
      { raw: "end_turn", text: ["done"] },
    ])
    await turns(session, [["c1"], []])
    expect(
      [0, 1].map((n) => ({
        effort: sent(model, n).providerOptions?.["anthropic"]?.["effort"],
        max: sent(model, n).maxOutputTokens,
      }))
    ).toEqual([
      { effort: "medium", max: 16000 },
      { effort: "low", max: 8192 },
    ])
  })

  it("keeps the configured effort on a session that starts after a build save", async () => {
    const { model, session } = anthropic(
      [{ raw: "end_turn", text: ["done"] }],
      {},
      { buildSaves: 2 }
    )
    await session.next(undefined, io())
    expect(sent(model, 0).providerOptions?.["anthropic"]?.["effort"]).toBe(
      "low"
    )
    expect(sent(model, 0).maxOutputTokens).toBe(8192)
  })

  it("keeps provider history append-only from turn to turn", async () => {
    const { model, session } = openai([
      { raw: "tool_calls", text: ["one"], calls: [call("c1")] },
      { raw: "tool_calls", calls: [call("c2"), call("c3", "save", "{}")] },
      { raw: "stop", text: ["done"] },
    ])
    await turns(session, [["c1"], ["c2", "c3"], []])
    const [first, second, third] = [0, 1, 2].map((n) => messages(model, n))
    expect(second?.slice(0, first?.length)).toEqual(first ?? [])
    expect(third?.slice(0, second?.length)).toEqual(second ?? [])
    expect(third?.map((m) => m.role)).toEqual([
      "user",
      "assistant",
      "tool",
      "assistant",
      "tool",
    ])
  })

  it("returns reasoning parts to Anthropic exactly as they were sent", async () => {
    const { model, session } = anthropic([
      {
        raw: "tool_use",
        reasoning: { text: "think first", metadata: { signature: "sig-1" } },
        text: ["looking"],
        calls: [call("c1")],
      },
      { raw: "end_turn", text: ["done"] },
    ])
    await turns(session, [["c1"], []])
    expect(partsOf(model, 1, "assistant")[0]).toEqual([
      {
        type: "reasoning",
        text: "think first",
        providerOptions: { anthropic: { signature: "sig-1" } },
      },
      { type: "text", text: "looking" },
      {
        type: "tool-call",
        toolCallId: "c1",
        toolName: "list",
        input: { q: "a" },
      },
    ])
  })

  it("drops reasoning for OpenAI-compatible providers and labels errors in the result text", async () => {
    const { model, session } = openai([
      {
        raw: "tool_calls",
        reasoning: { text: "hidden", metadata: {} },
        calls: [call("c1")],
      },
      { raw: "stop", text: ["done"] },
    ])
    await session.next(undefined, io())
    await session.next([result("c1", "bad input", { isError: true })], io())
    expect(partsOf(model, 1, "assistant")[0]?.map((part) => part.type)).toEqual(
      ["tool-call"]
    )
    expect(toolOutputs(model, 1)).toEqual([
      { type: "text", value: "ERROR: bad input" },
    ])
  })

  it("marks error results with the error flag for Anthropic", async () => {
    const { model, session } = anthropic([
      { raw: "tool_use", calls: [call("c1")] },
      { raw: "end_turn", text: ["done"] },
    ])
    await session.next(undefined, io())
    await session.next([result("c1", "bad input", { isError: true })], io())
    expect(toolOutputs(model, 1)).toEqual([
      { type: "error-text", value: "bad input" },
    ])
  })

  it("strips reasoning from all but the last kept turn and cuts tool results when compacting", async () => {
    const reasoning = (text: string) => ({
      text,
      metadata: { signature: `sig-${text}` },
    })
    const { model, session } = anthropic([
      {
        raw: "tool_use",
        reasoning: reasoning("a"),
        calls: [call("c1")],
      },
      {
        raw: "tool_use",
        reasoning: reasoning("b"),
        calls: [call("c2")],
      },
      { raw: "end_turn", text: ["after compaction"] },
    ])
    await session.next(undefined, io())
    await session.next([result("c1", "x".repeat(100))], io())
    await session.compact({
      message: "a fresh brief",
      tailTurns: 4,
      tailBytes: 1 << 20,
      resultBytes: 10,
    })
    await session.next([result("c2", "y".repeat(5))], io())
    const sentNow = messages(model, 2)
    expect(sentNow[0]).toMatchObject({
      role: "user",
      content: [{ type: "text", text: "a fresh brief" }],
    })
    expect(
      partsOf(model, 2, "assistant").map((parts) =>
        parts.filter((p) => p.type === "reasoning").map((p) => p.text)
      )
    ).toEqual([[], ["b"]])
    expect(toolOutputs(model, 2)).toEqual([
      {
        type: "text",
        value: `${"x".repeat(10)}\n[cut from 100 bytes; call the tool again for the full result]`,
      },
      { type: "text", value: "yyyyy" },
    ])
  })

  it("keeps only the tail turns that fit the byte budget when compacting", async () => {
    const { model, session } = openai([
      { raw: "tool_calls", calls: [call("c1", "list", '{"q":"first"}')] },
      { raw: "tool_calls", calls: [call("c2", "list", '{"q":"second"}')] },
      { raw: "stop", text: ["done"] },
    ])
    await session.next(undefined, io())
    await session.next([result("c1", "a".repeat(40))], io())
    await session.compact({
      message: "again",
      tailTurns: 4,
      tailBytes: 30,
      resultBytes: 1 << 10,
    })
    await session.next([result("c2")], io())
    expect(messages(model, 2).map((m) => m.role)).toEqual([
      "user",
      "assistant",
      "tool",
    ])
    expect(partsOf(model, 2, "assistant")[0]).toMatchObject([
      { toolCallId: "c2" },
    ])
  })

  it("drops a plain answer when compacting so the session can go on", async () => {
    const { model, session } = openai([
      { raw: "tool_calls", calls: [call("c1")] },
      { raw: "stop", text: ["all done"] },
      { raw: "stop", text: ["done again"] },
    ])
    await turns(session, [["c1"], []])
    await expect(session.next(undefined, io())).rejects.toThrow(SessionError)
    await session.compact({
      message: "you did not save",
      tailTurns: 4,
      tailBytes: 1 << 20,
      resultBytes: 1 << 10,
    })
    await session.next(undefined, io())
    expect(messages(model, 2).map((m) => m.role)).toEqual([
      "user",
      "assistant",
      "tool",
    ])
  })

  it("stubs old read results in what it sends but keeps them whole in history", async () => {
    const big = "r".repeat(300)
    const { model, session } = openai(
      [
        { raw: "tool_calls", calls: [call("c1"), call("c2", "save", "{}")] },
        { raw: "tool_calls", calls: [call("c3")] },
        { raw: "tool_calls", calls: [call("c4")] },
        { raw: "stop", text: ["done"] },
      ],
      { pruning: { keepTurns: 1, stepBytes: 100 } }
    )
    await session.next(undefined, io())
    await session.next(
      [result("c1", big), result("c2", "saved", { prunable: false })],
      io()
    )
    await session.next(
      [result("c3", big, { isError: true, prunable: false })],
      io()
    )
    await session.next([result("c4", "fresh")], io())
    expect(toolOutputs(model, 3)).toEqual([
      { type: "text", value: prunedResult },
      { type: "text", value: "saved" },
      { type: "text", value: `ERROR: ${big}` },
      { type: "text", value: "fresh" },
    ])
    expect(JSON.stringify(Reflect.get(session, "history"))).toContain(
      `{"type":"text","value":"${big}"}`
    )
  })

  it("retries a retryable provider error itself, with one provider request per attempt", async () => {
    const { model, env, session } = anthropic([
      overloaded(),
      overloaded(),
      { raw: "end_turn", text: ["done"] },
    ])
    const turnIO = io()
    const answer = await session.next(undefined, turnIO)
    expect(answer.attempts).toBe(3)
    expect(model.doStreamCalls).toHaveLength(3)
    expect(env.waits).toEqual([500, 1000])
    expect(turnIO.attempts).toEqual([0, 0, 0])
  })

  it("gives up after four attempts and reports the provider's details", async () => {
    const { model, env, session } = anthropic([
      overloaded(),
      overloaded(),
      overloaded(),
      overloaded(),
    ])
    const error = await failure(session.next(undefined, io()))
    expect(model.doStreamCalls).toHaveLength(4)
    expect(env.waits).toHaveLength(3)
    expect(error).toMatchObject({
      failure: "provider_error",
      status: 529,
      type: "overloaded_error",
      requestId: "req_1",
      providerMessage: "",
    })
  })

  it("does not retry a client error", async () => {
    const badRequest = new APICallError({
      message: "bad",
      url: "u",
      requestBodyValues: {},
      statusCode: 400,
      responseBody: JSON.stringify({
        error: {
          type: "invalid_request_error",
          message: "key sk-test-secret is\u0007 wrong",
        },
      }),
    })
    const { model, session } = anthropic([badRequest], {
      log_provider_errors: true,
    })
    const error = await failure(session.next(undefined, io()))
    expect(model.doStreamCalls).toHaveLength(1)
    expect(error.status).toBe(400)
    expect(error.providerMessage).toBe("key [redacted] is  wrong")
  })

  it("stops retrying when the next wait would pass the request deadline", async () => {
    const model = mock([overloaded(), overloaded()])
    const env = freshEnv()
    let now = 0
    env.now = () => (now += 700_000)
    const session = createAnthropicSession(
      settings(),
      start(),
      new AbortController().signal,
      { model, env }
    )
    await failure(session.next(undefined, io()))
    expect(model.doStreamCalls).toHaveLength(1)
  })

  it("sends a cut-off call once more at the configured limit and sums both", async () => {
    const { model, session } = anthropic([
      { raw: "tool_use", calls: [call("c1")] },
      { raw: "max_tokens", usage: { noCache: 7, output: 8192 } },
      { raw: "end_turn", text: ["done"], usage: { noCache: 3, output: 4 } },
    ])
    await session.next(undefined, io())
    const answer = await session.next([result("c1")], io())
    expect(sent(model, 1).maxOutputTokens).toBe(8192)
    expect(sent(model, 2).maxOutputTokens).toBe(16000)
    expect(messages(model, 2)).toEqual(messages(model, 1))
    expect(answer).toEqual({
      turn: {
        text: "done",
        toolCalls: [],
        stop: "end_turn",
        usage: {
          inputTokens: 10,
          outputTokens: 8196,
          cacheReadTokens: 0,
          cacheWriteTokens: 0,
          calls: 1,
        },
      },
      attempts: 2,
    })
  })

  it("charges a cut-off call to a resend that fails", async () => {
    const { session } = anthropic([
      { raw: "tool_use", calls: [call("c1")] },
      { raw: "max_tokens", usage: { noCache: 7, output: 9 } },
      new APICallError({
        message: "bad",
        url: "u",
        requestBodyValues: {},
        statusCode: 400,
      }),
    ])
    await session.next(undefined, io())
    const error = await failure(session.next([result("c1")], io()))
    expect(error.spent).toEqual({
      inputTokens: 7,
      outputTokens: 9,
      cacheReadTokens: 0,
      cacheWriteTokens: 0,
    })
  })

  it("leaves history unchanged when a call at the configured limit is cut off", async () => {
    const { model, session } = anthropic([
      { raw: "max_tokens", text: ["partial"] },
      { raw: "end_turn", text: ["done"] },
    ])
    const cut = await session.next(undefined, io())
    expect(cut.turn.stop).toBe("max_tokens")
    await session.next(undefined, io())
    expect(messages(model, 1)).toEqual(messages(model, 0))
  })

  it.each([
    ["refusal", "refusal"],
    ["model_context_window_exceeded", "max_tokens"],
    ["stop_sequence", "end_turn"],
  ])("maps Anthropic's %s finish to %s", async (raw, stop) => {
    const { session } = anthropic([{ raw, text: ["x"] }])
    expect<string>((await session.next(undefined, io())).turn.stop).toBe(stop)
  })

  it("fails an unknown finish reason and still charges its tokens", async () => {
    const { session } = anthropic([
      { raw: "pause_turn", text: ["x"], usage: { noCache: 4, output: 2 } },
    ])
    const error = await failure(session.next(undefined, io()))
    expect(error).toMatchObject({
      reason: "unknown_finish",
      reasonDetail: "pause_turn",
    })
    expect(error.spent.outputTokens).toBe(2)
  })

  it.each([
    [
      "the tokens the provider reported in raw chunks",
      [
        { type: "stream-start", warnings: [] },
        {
          type: "raw",
          rawValue: {
            type: "message_start",
            message: {
              usage: { input_tokens: 40, cache_read_input_tokens: 2 },
            },
          },
        },
        {
          type: "raw",
          rawValue: { type: "message_delta", usage: { output_tokens: 6 } },
        },
      ],
      { inputTokens: 160, outputTokens: 24, cacheReadTokens: 8 },
    ],
    [
      "nothing before the response started",
      [{ type: "stream-start", warnings: [] }],
      { inputTokens: 0, outputTokens: 0 },
    ],
  ] satisfies Array<[string, Part[], object]>)(
    "charges every attempt of a broken stream with %s",
    async (_name, parts, spent) => {
      const { session } = anthropic(
        Array.from({ length: 4 }, () => brokenAfter(parts))
      )
      const error = await failure(session.next(undefined, io()))
      expect(error).toMatchObject({
        failure: "provider_error",
        reason: "request_failed",
        reasonDetail: "TypeError",
      })
      expect(error.spent).toMatchObject(spent)
    }
  )

  it("estimates the input of a broken stream that started without reporting usage", async () => {
    const parts: Part[] = [
      { type: "stream-start", warnings: [] },
      { type: "text-start", id: "t" },
    ]
    const { session } = anthropic(
      Array.from({ length: 4 }, () => brokenAfter(parts))
    )
    const error = await failure(session.next(undefined, io()))
    expect(error.spent.inputTokens).toBeGreaterThan(0)
    expect(error.spent.inputTokens % 4).toBe(0)
  })

  it("retries a stream that ends without a finish part", async () => {
    const parts: Part[] = [{ type: "stream-start", warnings: [] }]
    const { model, session } = anthropic([
      () => Promise.resolve(stream(parts)),
      { raw: "end_turn", text: ["done"] },
    ])
    const answer = await session.next(undefined, io())
    expect(answer.attempts).toBe(2)
    expect(model.doStreamCalls).toHaveLength(2)
  })

  it("reports an error part by its type", async () => {
    const parts: Part[] = [
      { type: "stream-start", warnings: [] },
      { type: "error", error: { type: "overloaded_error" } },
    ]
    const steps = Array.from(
      { length: 4 },
      () => () => Promise.resolve(stream(parts))
    )
    const { session } = anthropic(steps)
    expect(await failure(session.next(undefined, io()))).toMatchObject({
      reason: "stream_error",
      reasonDetail: "overloaded_error",
    })
  })

  it("rejects with the turn's reason when the turn is aborted", async () => {
    const controller = new AbortController()
    const { session } = anthropic([
      (options) => {
        controller.abort(new Error("run ended"))
        return Promise.resolve(
          stream([{ type: "stream-start", warnings: [] }])
        ).then((s) => {
          options.abortSignal?.throwIfAborted()
          return s
        })
      },
    ])
    await expect(
      session.next(undefined, io(controller.signal))
    ).rejects.toThrow("run ended")
  })

  it("skips provider-executed tool calls and sends an invalid call's input as an empty object", async () => {
    const { model, session } = anthropic([
      () =>
        Promise.resolve(
          stream([
            { type: "stream-start", warnings: [] },
            {
              type: "tool-call",
              toolCallId: "web",
              toolName: "web_search",
              input: "{}",
              providerExecuted: true,
            },
            {
              type: "tool-call",
              toolCallId: "c1",
              toolName: "nope",
              input: "not json",
            },
            {
              type: "finish",
              finishReason: { unified: "tool-calls", raw: "tool_use" },
              usage: {
                inputTokens: {
                  total: 1,
                  noCache: 1,
                  cacheRead: 0,
                  cacheWrite: 0,
                },
                outputTokens: { total: 1, text: 1, reasoning: undefined },
              },
            },
          ])
        ),
      { raw: "end_turn", text: ["done"] },
    ])
    const answer = await session.next(undefined, io())
    expect(answer.turn.toolCalls).toEqual([
      { id: "c1", name: "nope", input: "not json" },
    ])
    await session.next([result("c1", "unknown tool", { isError: true })], io())
    expect(partsOf(model, 1, "assistant")[0]).toEqual([
      { type: "tool-call", toolCallId: "c1", toolName: "nope", input: {} },
    ])
  })

  it.each([
    ["results after a plain answer", [[]], [result("c9")]],
    ["too few results", [["c1"]], []],
    ["a result for another call", [["c1"]], [result("c2")]],
  ])("refuses %s", async (_name, before, results) => {
    const { session } = anthropic([
      before[0]?.length === 0
        ? { raw: "end_turn", text: ["done"] }
        : { raw: "tool_use", calls: [call("c1")] },
    ])
    await session.next(undefined, io())
    await expect(session.next(results, io())).rejects.toThrow(SessionError)
  })

  it.each([
    [{ type: "array" }, 'input schema type must be "object", got array'],
    [{ properties: [] }, "properties must be an object"],
    [{ required: [1] }, "required must be an array of strings"],
    [[], "input schema is not a JSON object"],
  ])("refuses the tool schema %j", async (inputSchema, message) => {
    const { session } = anthropic([{ raw: "end_turn", text: ["x"] }])
    const turnIO = {
      ...io(),
      tools: [
        { name: "bad", description: "", inputSchema } as {
          name: string
          description: string
          inputSchema: Record<string, unknown>
        },
      ],
    }
    await expect(session.next(undefined, turnIO)).rejects.toThrow(message)
  })

  it("passes text to the caller as it streams", async () => {
    const { session } = anthropic([
      { raw: "end_turn", text: ["Hel", "", "lo"] },
    ])
    const turnIO = io()
    const answer = await session.next(undefined, turnIO)
    expect(turnIO.texts).toEqual(["Hel", "lo"])
    expect(answer.turn.text).toBe("Hello")
  })
})
