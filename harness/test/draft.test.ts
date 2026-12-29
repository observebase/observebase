import { afterEach, beforeEach, describe, expect, it, spyOn } from "bun:test"
import { draftFailure, draftLoop, runDraft } from "../src/draft"
import type { DraftApi } from "../src/mcp"
import {
  type ClaimDraftAnswer,
  type DraftJob,
  type FinishDraftAnswer,
  type FinishDraftInput,
  modelSettings,
} from "../src/protocol"
import {
  CallError,
  NoFixtureError,
  type SessionFactory,
  type Start,
  type ToolResult,
  type Turn,
  type TurnIO,
} from "../src/session/types"
import { checkClaimInput } from "./claimSchemas"
import { factory, fixtureDir } from "./harness"

let logs: string[] = []
let restoreStderr = () => {}

beforeEach(() => {
  logs = []
  const spy = spyOn(process.stderr, "write").mockImplementation((line) => {
    logs.push(String(line))
    return true
  })
  restoreStderr = () => {
    spy.mockRestore()
  }
})

afterEach(() => {
  restoreStderr()
})

function job(extra: Partial<DraftJob> = {}): DraftJob {
  return {
    id: "draft-1",
    system: "draft system",
    prompt: "p95 of checkout",
    context: "metrics: http_request_duration_seconds",
    tools: [
      {
        name: "submit_query",
        description: "Submits the query.",
        input_schema: { type: "object" },
      },
    ],
    model: modelSettings.parse({ provider: "replay" }),
    timeout_seconds: 60,
    ...extra,
  }
}

class Drafts implements DraftApi {
  readonly finished: FinishDraftInput[] = []
  claims: Array<ClaimDraftAnswer | Error> = []
  answers: FinishDraftAnswer[] = []
  readonly stopper = new AbortController()

  claimDraft(): Promise<ClaimDraftAnswer> {
    const next = this.claims.shift()
    if (next === undefined) {
      this.stopper.abort()
      return Promise.resolve({ draft: null })
    }
    return next instanceof Error ? Promise.reject(next) : Promise.resolve(next)
  }

  finishDraft(input: FinishDraftInput): Promise<FinishDraftAnswer> {
    checkClaimInput("finish_draft", input)
    this.finished.push(input)
    return Promise.resolve(this.answers.shift() ?? { done: true, results: [] })
  }
}

function turn(calls: Array<[string, string]>, stop: Turn["stop"]): Turn {
  return {
    text: "never sent",
    toolCalls: calls.map(([name, input], i) => ({ id: `c${i}`, name, input })),
    stop,
    usage: {
      inputTokens: 5,
      outputTokens: 6,
      cacheReadTokens: 7,
      cacheWriteTokens: 8,
      calls: 1,
    },
  }
}

function scripted(steps: Array<Turn | Error>) {
  const seen = {
    starts: [] as Start[],
    results: [] as Array<ToolResult[] | undefined>,
    ios: [] as TurnIO[],
  }
  const make: SessionFactory = (_settings, start) => {
    seen.starts.push(start)
    return Promise.resolve({
      compact: () => Promise.resolve(),
      save: () => undefined,
      restore: () => undefined,
      next: (results, io) => {
        seen.results.push(results)
        seen.ios.push(io)
        const step = steps.shift()
        if (step === undefined || step instanceof Error) {
          return Promise.reject(step ?? new Error("no more turns"))
        }
        return Promise.resolve({ turn: step, attempts: 1 })
      },
    })
  }
  return { make, seen }
}

describe("a draft", () => {
  it("reports each turn and feeds the server's results into the next", async () => {
    const drafts = new Drafts()
    drafts.answers = [
      {
        done: false,
        results: [{ call_id: "c0", content: "bad query", is_error: true }],
      },
      { done: true, results: [] },
    ]
    const { make, seen } = scripted([
      turn([["submit_query", '{"query":"up"}']], "tool_use"),
      turn([["submit_query", '{"query":"rate(up[5m])"}']], "tool_use"),
    ])
    await runDraft(drafts, job(), make, new AbortController().signal)
    expect(drafts.finished).toMatchObject([
      {
        id: "draft-1",
        turn: {
          stop: "tool_use",
          tool_calls: [
            { id: "c0", name: "submit_query", input: { query: "up" } },
          ],
        },
        usage: {
          input_tokens: 5,
          output_tokens: 6,
          cache_read_tokens: 7,
          cache_write_tokens: 8,
        },
      },
      expect.objectContaining({
        turn: {
          stop: "tool_use",
          tool_calls: [
            {
              id: "c0",
              name: "submit_query",
              input: { query: "rate(up[5m])" },
            },
          ],
        },
      }),
    ])
    expect(seen.results).toEqual([
      undefined,
      [{ callId: "c0", content: "bad query", isError: true, prunable: false }],
    ])
    expect(seen.starts[0]).toMatchObject({
      system: "draft system",
      prompt: "p95 of checkout",
      buildSaves: 0,
      pruning: { keepTurns: 0, stepBytes: 0 },
      logFields: { draft_id: "draft-1" },
    })
    expect(seen.starts[0]?.userMessage).toContain(
      "metrics: http_request_duration_seconds"
    )
    expect(seen.ios[0]?.tools).toEqual([
      {
        name: "submit_query",
        description: "Submits the query.",
        inputSchema: { type: "object" },
      },
    ])
    expect(JSON.stringify(drafts.finished)).not.toContain("never sent")
  })

  it.each(["up", "[1]", '"up"', "null"])(
    "reports a tool input %p that is not an object as an empty one, so the server can answer it",
    async (input) => {
      const drafts = new Drafts()
      const { make } = scripted([turn([["submit_query", input]], "tool_use")])
      await runDraft(drafts, job(), make, new AbortController().signal)
      expect(drafts.finished).toMatchObject([
        {
          turn: {
            tool_calls: [{ id: "c0", name: "submit_query", input: {} }],
          },
        },
      ])
    }
  )

  it("reports a failed model call by its failure and stops", async () => {
    const drafts = new Drafts()
    drafts.answers = [{ done: false, results: [] }]
    const { make } = scripted([new CallError("anthropic", "rate_limited", 429)])
    await runDraft(drafts, job(), make, new AbortController().signal)
    expect(drafts.finished).toMatchObject([
      { id: "draft-1", failure: "rate_limited" },
    ])
    expect(logs.find((l) => l.includes("llm call finished"))).toContain(
      '"draft_id":"draft-1"'
    )
  })

  it("reports a session that cannot start", async () => {
    const drafts = new Drafts()
    await runDraft(
      drafts,
      job({
        prompt: "no fixture has this prompt",
        model: modelSettings.parse({
          provider: "replay",
          replay_dir: fixtureDir,
        }),
      }),
      factory,
      new AbortController().signal
    )
    expect(drafts.finished).toMatchObject([
      { id: "draft-1", failure: "no_fixture" },
    ])
  })

  it.each([
    [new NoFixtureError(), "no_fixture"],
    [new CallError("openai", "call_timeout"), "call_timeout"],
    [new CallError("openai", "provider_error", 500), "provider_error"],
    [new CallError("openai", "provider_auth", 401), "provider_auth"],
    [new Error("x"), "error"],
  ])("names the failure of %p as %s", (error, failure) => {
    expect<string>(draftFailure(error)).toBe(failure)
  })
})

describe("the draft loop", () => {
  it("keeps claiming while drafts run and waits for them before it returns", async () => {
    const drafts = new Drafts()
    drafts.claims = [
      { draft: null },
      new Error("down"),
      { draft: job({ id: "a" }) },
      { draft: job({ id: "b" }) },
    ]
    const sleeps: number[] = []
    const { make } = scripted([
      turn([], "end_turn"),
      new CallError("anthropic", "provider_error", 500),
    ])
    await draftLoop(drafts, make, drafts.stopper.signal, {
      waitSeconds: 0,
      initialBackoffMs: 10,
      sleep: (ms) => {
        sleeps.push(ms)
        return Promise.resolve()
      },
    })
    expect(sleeps).toEqual([10])
    expect(drafts.finished.map((f) => [f.id, f.failure])).toEqual([
      ["a", undefined],
      ["b", "provider_error"],
    ])
  })

  it("logs a draft whose finish fails and stops on shutdown", async () => {
    const drafts = new Drafts()
    drafts.claims = [{ draft: job() }]
    drafts.finishDraft = () => Promise.reject(new Error("gone"))
    await draftLoop(
      drafts,
      scripted([turn([], "end_turn")]).make,
      drafts.stopper.signal,
      { sleep: () => Promise.resolve() }
    )
    expect(logs.some((l) => l.includes('"msg":"draft failed"'))).toBe(true)
  })

  it("stops when claiming fails after shutdown", async () => {
    const drafts = new Drafts()
    drafts.claimDraft = () => {
      drafts.stopper.abort()
      return Promise.reject(new Error("aborted"))
    }
    await draftLoop(drafts, factory, drafts.stopper.signal)
    expect(logs.some((l) => l.includes("claim_draft failed"))).toBe(false)
  })
})
