import { afterEach, describe, expect, it, jest } from "bun:test"
import {
  Pruner,
  cutResult,
  tailStart,
  truncateUtf8,
} from "../src/session/mechanics/compact"
import {
  maxProviderMessageBytes,
  scrubMessage,
  toCallError,
  type ErrorContext,
} from "../src/session/mechanics/errors"
import {
  cutToolResults,
  endsInPlainAnswer,
  messageBytes,
  pruneView,
  userMessage,
  withoutReasoning,
} from "../src/session/mechanics/history"
import { failedCallFields } from "../src/run"
import { IdleWatch } from "../src/session/mechanics/idle"
import {
  maxAttempts,
  parseRetryAfter,
  retry,
  retryWaitMs,
  retryable,
  sleepOrAbort,
} from "../src/session/mechanics/retry"
import { estimateTokens } from "../src/session/mechanics/tokens"
import { cutOffEarly, forCall, stepUp } from "../src/session/mechanics/tuning"
import { CallError, type CallFailure } from "../src/session/types"
import { freshEnv } from "./sdk"

afterEach(() => {
  jest.useRealTimers()
})

function context(overrides: Partial<ErrorContext> = {}): ErrorContext {
  return {
    provider: "anthropic",
    apiKey: "sk-secret",
    logProviderErrors: true,
    requestIdHeader: "request-id",
    turn: new AbortController().signal,
    call: new AbortController().signal,
    ...overrides,
  }
}

function abortedSignal(): AbortSignal {
  const controller = new AbortController()
  controller.abort(new Error("stopped"))
  return controller.signal
}

describe("tuning", () => {
  it.each([
    ["low", "medium"],
    ["medium", "high"],
    ["high", "high"],
    ["", ""],
  ])("steps the effort %j up to %j", (from, to) => {
    expect(stepUp(from)).toBe(to)
  })

  it.each([
    [16000, 8192],
    [32000, 16000],
    [4000, 4000],
  ])(
    "halves %d max tokens to %d after the planning call, never below 8192 or above the limit",
    (configured, halved) => {
      expect(forCall({ effort: "low", maxTokens: configured }, false)).toEqual({
        effort: "low",
        maxTokens: halved,
      })
      expect(forCall({ effort: "low", maxTokens: configured }, true)).toEqual({
        effort: "medium",
        maxTokens: configured,
      })
    }
  )

  it.each([
    [8192, "max_tokens", true],
    [16000, "max_tokens", false],
    [8192, "end_turn", false],
  ] as const)(
    "resends a %d-token call stopped by %s: %p",
    (sent, stop, again) => {
      expect(
        cutOffEarly(
          { effort: "", maxTokens: 16000 },
          { effort: "", maxTokens: sent },
          stop
        )
      ).toBe(again)
    }
  )
})

describe("compaction helpers", () => {
  it("cuts UTF-8 text on a character boundary", () => {
    expect(truncateUtf8("aé", 2)).toBe("a")
    expect(truncateUtf8("aé", 3)).toBe("aé")
  })

  it.each([
    ["short", 10, "short"],
    ["long text", 0, "long text"],
    [
      "long text",
      4,
      "long\n[cut from 9 bytes; call the tool again for the full result]",
    ],
  ])("cuts the result %j at %d bytes", (content, limit, want) => {
    expect(cutResult(content, limit)).toBe(want)
  })

  const turn = (bytes: number) => [
    { assistant: true, bytes },
    { assistant: false, bytes },
  ]

  it.each([
    ["no assistant turn", [{ assistant: false, bytes: 1 }], 4, 100, 1],
    [
      "every turn when they fit",
      [...turn(5), ...turn(5), ...turn(5)],
      4,
      100,
      0,
    ],
    [
      "the last turns by count",
      [...turn(5), ...turn(5), ...turn(5)],
      2,
      100,
      2,
    ],
    ["the last turns by bytes", [...turn(5), ...turn(5), ...turn(5)], 4, 25, 2],
    ["the last turn even when it is too big", turn(50), 4, 10, 0],
  ])("keeps %s", (_name, messages, turns, bytes, startAt) => {
    expect(tailStart(messages, turns, bytes)).toBe(startAt)
  })

  it("moves the prune boundary only once old read results reach the step size", () => {
    const pruner = new Pruner({ keepTurns: 1, stepBytes: 100 })
    pruner.note([
      { callId: "a", prunable: true },
      { callId: "s", prunable: false },
    ])
    const view = (bytes: number) => [
      { assistant: true, results: [] },
      {
        assistant: false,
        results: [
          { id: "a", bytes },
          { id: "s", bytes: 1000 },
        ],
      },
      { assistant: true, results: [] },
    ]
    expect(pruner.boundary(view(99))).toBe(0)
    expect(pruner.boundary(view(100))).toBe(2)
    expect(pruner.prunable("a")).toBe(true)
    expect(pruner.prunable("s")).toBe(false)
    pruner.reset()
    expect(pruner.boundary(view(1))).toBe(0)
    expect(new Pruner({ keepTurns: 0, stepBytes: 1 }).boundary(view(500))).toBe(
      0
    )
  })

  it("estimates tokens from UTF-8 bytes", () => {
    expect(estimateTokens([])).toBe(0)
    expect(estimateTokens(["abcd", "é"])).toBe(2)
  })
})

describe("history helpers", () => {
  const result = (output: unknown) => ({
    role: "tool" as const,
    content: [
      {
        type: "tool-result" as const,
        toolCallId: "a",
        toolName: "t",
        output: output as { type: "text"; value: string },
      },
    ],
  })

  it.each([
    [{ role: "user", content: [{ type: "text", text: "héllo" }] }, 6],
    [
      {
        role: "user",
        content: [
          { type: "text", text: "ab" },
          {
            type: "file",
            mediaType: "image/png",
            data: { type: "url", url: new URL("https://x/y.png") },
          },
        ],
      },
      2,
    ],
    [{ role: "system", content: "ignored" }, 0],
    [
      {
        role: "assistant",
        content: [
          { type: "reasoning", text: "not counted" },
          { type: "text", text: "abc" },
          {
            type: "tool-call",
            toolCallId: "a",
            toolName: "t",
            input: { q: 1 },
          },
        ],
      },
      10,
    ],
    [result({ type: "execution-denied", reason: "nope" }), 4],
    [result({ type: "execution-denied" }), 0],
    [result({ type: "json", value: { a: 1 } }), 7],
    [result({ type: "text", value: "x".repeat(50) }), 10],
  ])("weighs %j as %d bytes with results kept to 10", (message, bytes) => {
    expect(messageBytes(message as never, 10)).toBe(bytes)
  })

  it("lists result ids and sizes for pruning", () => {
    expect(pruneView([result({ type: "json", value: [1] })])).toEqual([
      { assistant: false, results: [{ id: "a", bytes: 3 }] },
    ])
  })

  it("leaves messages it does not apply to unchanged", () => {
    const user = userMessage("x")
    expect(cutToolResults(user, 1)).toBe(user)
    expect(withoutReasoning(user)).toBe(user)
    expect(endsInPlainAnswer([])).toBe(false)
    expect(endsInPlainAnswer([user])).toBe(false)
  })

  it("cuts a JSON result as text", () => {
    expect(
      cutToolResults(result({ type: "json", value: { long: "abcdef" } }), 4)
    ).toEqual(
      result({
        type: "text",
        value:
          '{"lo\n[cut from 17 bytes; call the tool again for the full result]',
      })
    )
  })
})

describe("provider errors", () => {
  it("redacts the key, drops unprintable characters and caps the message", () => {
    expect(scrubMessage("bad sk-secret\u0000 here\ud800", "sk-secret")).toBe(
      "bad [redacted]  here"
    )
    expect(scrubMessage("x".repeat(5000), "")).toHaveLength(
      maxProviderMessageBytes
    )
  })

  it.each([
    [{ statusCode: 429 }, "rate_limited", 429],
    [{ statusCode: 503 }, "provider_error", 503],
    [{ statusCode: 0 }, "provider_error", 0],
  ])("maps %j to %s", (error, failure, status) => {
    const mapped = toCallError(error, context(), undefined)
    expect(mapped).toMatchObject({ failure, status })
  })

  it.each([
    ["anthropic 401", 401, { type: "authentication_error" }],
    ["anthropic 403", 403, { type: "permission_error" }],
    [
      "openai 401",
      401,
      { type: "invalid_request_error", code: "invalid_api_key" },
    ],
    [
      "openai-compatible 401 with another code",
      401,
      { type: "invalid_request_error", code: "incorrect_api_key" },
    ],
    [
      "openai 403",
      403,
      { type: "invalid_request_error", code: "permission_denied" },
    ],
    ["a bare 401", 401, {}],
    ["a bare 403", 403, {}],
    [
      "a typed refusal without a refusing status",
      400,
      { type: "authentication_error" },
    ],
    [
      "a coded refusal without a refusing status",
      400,
      { code: "invalid_api_key" },
    ],
  ])("maps %s to provider_auth", (_name, status, envelope) => {
    const mapped = toCallError(
      { statusCode: status, data: { error: envelope } },
      context(),
      undefined
    )
    expect(mapped).toMatchObject({ failure: "provider_auth", status })
  })

  it.each([
    [400, { type: "invalid_request_error", code: "context_length_exceeded" }],
    [404, { type: "not_found_error" }],
    [429, { type: "authentication_error" }],
    [500, { type: "api_error" }],
  ])("keeps %d with %j out of provider_auth", (status, envelope) => {
    const mapped = toCallError(
      { statusCode: status, data: { error: envelope } },
      context(),
      undefined
    )
    expect(mapped).not.toMatchObject({ failure: "provider_auth" })
  })

  it("keeps the provider message of a refused key out of the error and the log even when provider messages are logged", () => {
    const mapped = toCallError(
      {
        statusCode: 401,
        data: {
          error: {
            type: "invalid_request_error",
            code: "invalid_api_key",
            message: "Incorrect API key provided: sk-abc****wxyz",
          },
        },
      },
      context({ logProviderErrors: true }),
      undefined
    )
    expect(mapped).toMatchObject({
      failure: "provider_auth",
      providerMessage: "",
    })
    expect(JSON.stringify(mapped)).not.toContain("sk-abc")
    expect(String(mapped)).not.toContain("sk-abc")
    expect(JSON.stringify(failedCallFields(mapped as CallError))).not.toContain(
      "sk-abc"
    )
    expect(failedCallFields(mapped as CallError)).not.toHaveProperty(
      "provider_error_message"
    )
  })

  it("reads the error envelope from parsed data and leaves out tokens that are not plain", () => {
    const mapped = toCallError(
      {
        statusCode: 400,
        data: {
          error: {
            type: "invalid request",
            code: 42,
            param: "messages",
            message: "uses sk-secret",
          },
        },
        responseHeaders: { "Request-Id": "req_9", "retry-after": "2" },
      },
      context(),
      undefined
    )
    expect(mapped).toMatchObject({
      type: "",
      code: "42",
      param: "messages",
      requestId: "req_9",
      retryAfterMs: 2000,
      providerMessage: "uses [redacted]",
    })
  })

  it("prefers an idle timeout, then the turn's own abort, then a request timeout", () => {
    const idle = new CallError("anthropic", "call_timeout", 0, true)
    expect(toCallError(new Error("x"), context(), idle)).toBe(idle)
    const turn = abortedSignal()
    expect(toCallError({ statusCode: 500 }, context({ turn }), undefined)).toBe(
      turn.reason
    )
    expect(
      toCallError(new Error("x"), context({ call: abortedSignal() }), undefined)
    ).toMatchObject({ failure: "call_timeout", idle: false })
  })

  it.each([
    [new TypeError("x"), "request_failed", "TypeError"],
    [{ type: "overloaded_error" }, "stream_error", "overloaded_error"],
    ["text", "stream_aborted", ""],
  ])("describes an unanswered request %p", (error, reason, detail) => {
    expect(toCallError(error, context(), undefined)).toMatchObject({
      reason,
      reasonDetail: detail,
    })
  })

  it.each([
    [400, 400],
    ["503", 503],
    [1302, 0],
    ["rate_limit_exceeded", 0],
  ])("reads code %p of a streamed error as status %d", (code, status) => {
    expect(
      toCallError({ message: "x", code }, context(), undefined)
    ).toMatchObject({ failure: "provider_error", status })
  })

  it("keeps the provider message out of the error's enumerable fields", () => {
    const error = new CallError("openai", "provider_error", 400, false, {
      providerMessage: "secret prompt text",
    })
    expect(JSON.stringify(error)).not.toContain("secret prompt text")
    expect(error.message).toBe("llm provider error: openai returned status 400")
  })
})

describe("retry", () => {
  const callError = (failure: CallFailure, status = 0, idle = false) =>
    new CallError("p", failure, status, idle)

  it.each([
    [callError("rate_limited", 429), true],
    [callError("call_timeout", 0, true), true],
    [callError("call_timeout"), false],
    [callError("provider_error"), true],
    [callError("provider_error", 529), true],
    [callError("provider_error", 400), false],
    [callError("provider_auth", 401), false],
    [callError("provider_auth", 403), false],
    [new Error("x"), false],
  ])("treats %p as retryable: %p", (error, want) => {
    expect(retryable(error)).toBe(want)
  })

  it.each([
    [undefined, 0],
    ["2", 2000],
    ["+3", 3000],
    ["0", 0],
    ["-1", 0],
    ["1.5", 0],
    ["Wed, 21 Oct 2015 07:28:00 GMT", 0],
    ["999", 60_000],
    ["99999999999999999999", 0],
  ])("reads Retry-After %p as %d ms", (header, ms) => {
    expect(parseRetryAfter(header)).toBe(ms)
  })

  it("backs off with jitter up to a cap and honours a longer Retry-After", () => {
    expect(retryWaitMs(0, undefined, () => 0)).toBe(500)
    expect(retryWaitMs(0, undefined, () => 0.999)).toBe(1000)
    expect(retryWaitMs(10, undefined, () => 0)).toBe(15_000)
    const asked = new CallError("p", "rate_limited", 429, false, {
      retryAfterMs: 120_000,
    })
    expect(retryWaitMs(0, asked, () => 0)).toBe(60_000)
  })

  it("stops at the attempt limit and never retries once the caller aborts", async () => {
    const env = freshEnv()
    let tries = 0
    await expect(
      retry(
        () => {
          tries++
          return Promise.reject(callError("rate_limited", 429))
        },
        new AbortController().signal,
        { env }
      )
    ).rejects.toThrow(CallError)
    expect(tries).toBe(maxAttempts)

    tries = 0
    await expect(
      retry(
        () => {
          tries++
          return Promise.reject(callError("rate_limited", 429))
        },
        abortedSignal(),
        { env }
      )
    ).rejects.toThrow(CallError)
    expect(tries).toBe(1)
  })

  it("throws the provider error when the wait is cut short", async () => {
    const env = freshEnv()
    env.sleep = () => Promise.reject(new Error("aborted"))
    const error = callError("rate_limited", 429)
    await expect(
      retry(() => Promise.reject(error), new AbortController().signal, { env })
    ).rejects.toBe(error)
  })

  it("sleeps until the time passes or the signal aborts", async () => {
    jest.useFakeTimers()
    const slept = sleepOrAbort(1000, new AbortController().signal)
    jest.advanceTimersByTime(1000)
    await slept
    const controller = new AbortController()
    const cut = sleepOrAbort(1000, controller.signal)
    controller.abort(new Error("stop"))
    await expect(cut).rejects.toThrow("stop")
    await expect(sleepOrAbort(1, abortedSignal())).rejects.toThrow("stopped")
  })
})

describe("the idle watch", () => {
  it("fires after the quiet time and reports an idle timeout only for itself", () => {
    jest.useFakeTimers()
    const watch = new IdleWatch(1000)
    const live = new AbortController().signal
    watch.touch()
    jest.advanceTimersByTime(999)
    watch.touch()
    jest.advanceTimersByTime(999)
    expect(watch.fired).toBe(false)
    expect(watch.failure(live, live, "anthropic")).toBeUndefined()
    jest.advanceTimersByTime(1)
    expect(watch.fired).toBe(true)
    expect(watch.signal.aborted).toBe(true)
    expect(watch.failure(live, live, "anthropic")).toMatchObject({
      failure: "call_timeout",
      idle: true,
    })
    expect(watch.failure(abortedSignal(), live, "anthropic")).toBeUndefined()
  })

  it("never fires without a timeout or after it stops", () => {
    jest.useFakeTimers()
    const off = new IdleWatch(0)
    off.touch()
    const stopped = new IdleWatch(10)
    stopped.touch()
    stopped.stop()
    jest.advanceTimersByTime(100)
    expect([off.fired, stopped.fired]).toEqual([false, false])
  })
})
