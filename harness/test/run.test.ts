import { afterEach, beforeEach, describe, expect, it, spyOn } from "bun:test"
import { readFileSync } from "node:fs"
import { join } from "node:path"
import { McpHttpError } from "../src/mcp/errors"
import {
  type BriefAnswer,
  type BriefInput,
  type RunBrief,
  ToolError,
  maxAgentStateBytes,
  runBrief,
} from "../src/protocol"
import {
  briefUnavailableMessage,
  failedCallFields,
  runLoop,
  toolsUnavailableMessage,
  widened,
} from "../src/run"
import {
  CallError,
  SessionError,
  type Compaction,
  type SessionFactory,
  type Start,
  type ToolResult,
  type TurnAnswer,
  type TurnIO,
  type TurnUsage,
} from "../src/session/types"
import {
  FakeClaim,
  claimed,
  factory,
  fixtureDir,
  meta,
  notYourRun,
  progress,
  reply,
} from "./harness"

const options = {
  heartbeatMs: 1e9,
  textFlushMs: 1e9,
  startRetry: { waitsMs: [0], budgetMs: 60_000 },
  finishRetry: { waitsMs: [0], budgetMs: 60_000 },
}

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

type Extra = Parameters<typeof claimed>[1]

async function play(
  claim: FakeClaim,
  prompt: string,
  extra: Extra = {},
  make: SessionFactory = factory,
  signal = new AbortController().signal
): Promise<FakeClaim> {
  await runLoop(claim, claimed(prompt, extra), make, signal, options)
  return claim
}

function saving(...saved: string[]): FakeClaim {
  const claim = new FakeClaim()
  claim.tools.handler = (call) =>
    Promise.resolve(
      saved.includes(call.name) ? reply({ meta: meta("saved") }) : reply()
    )
  return claim
}

function outcome(claim: FakeClaim) {
  return claim.finishes.map((finish) =>
    Object.fromEntries(
      Object.entries(finish).filter(
        ([key]) => key !== "usage" && key !== "run_id"
      )
    )
  )
}

function reasons(claim: FakeClaim) {
  return claim.briefs.map((b) => b.reason)
}

function steps(claim: FakeClaim) {
  return claim.reports.flatMap((r) => r.steps ?? [])
}

function lastUsage(claim: FakeClaim) {
  const usage = claim.finishes.at(-1)?.usage
  if (usage === undefined) {
    throw new Error("the run did not finish")
  }
  return usage
}

function brief(name: string, request: Partial<RunBrief["request"]> = {}) {
  const fixture = JSON.parse(
    readFileSync(join(fixtureDir, "brief", `${name}.json`), "utf8")
  ) as { brief: { request: Record<string, unknown> } }
  return runBrief.parse({
    ...fixture.brief,
    request: { ...fixture.brief.request, ...request },
  })
}

type Step =
  | {
      text?: string
      calls?: Array<[string, Record<string, unknown>?]>
      stop?: TurnAnswer["turn"]["stop"]
      usage?: Partial<TurnUsage>
      attempts?: number
    }
  | Error
  | ((io: TurnIO) => Promise<TurnAnswer>)

function scripted(steps: Step[]) {
  const seen = {
    starts: [] as Start[],
    compactions: [] as Compaction[],
    tools: [] as string[][],
    results: [] as Array<ToolResult[] | undefined>,
  }
  let n = 0
  const make: SessionFactory = (_settings, start) => {
    seen.starts.push(start)
    return Promise.resolve({
      compact: (c) => {
        seen.compactions.push(c)
        return Promise.resolve()
      },
      save: () => undefined,
      restore: () => undefined,
      next: async (results, io) => {
        seen.results.push(results)
        seen.tools.push(io.tools.map((t) => t.name))
        const step = steps[n++] ?? { text: "out of script" }
        if (step instanceof Error) {
          throw step
        }
        if (typeof step === "function") {
          return step(io)
        }
        if (step.text !== undefined) {
          io.onText(step.text)
        }
        const toolCalls = (step.calls ?? []).map(([name, input], i) => ({
          id: `call_${n}_${i}`,
          name,
          input: JSON.stringify(input ?? {}),
        }))
        return {
          turn: {
            text: step.text ?? "",
            toolCalls,
            stop: step.stop ?? (toolCalls.length > 0 ? "tool_use" : "end_turn"),
            usage: {
              inputTokens: 0,
              outputTokens: 0,
              cacheReadTokens: 0,
              cacheWriteTokens: 0,
              calls: 1,
              ...step.usage,
            },
          },
          attempts: step.attempts ?? 1,
        }
      },
    })
  }
  return { make, seen }
}

class FlakyClaim extends FakeClaim {
  briefFailures: Error[] = []

  override getRunBrief(input: BriefInput): Promise<BriefAnswer> {
    const failure = this.briefFailures.shift()
    if (failure !== undefined) {
      this.briefs.push(input)
      return Promise.reject(failure)
    }
    return super.getRunBrief(input)
  }
}

describe("a build run", () => {
  it("reads in parallel, saves, and finishes when the server settles the save", async () => {
    const claim = await play(saving("create_dashboard"), "create happy path")
    expect(claim.tools.calls.map((c) => c.name)).toEqual([
      "list_datasources",
      "list_metrics",
      "create_dashboard",
    ])
    expect(new Set(claim.tools.calls.map((c) => c.turn?.id)).size).toBe(1)
    expect(claim.tools.calls[0]?.turn).toMatchObject({ calls: 3, saves: 1 })
    expect(outcome(claim)).toEqual([{ attempt: 1, outcome: "succeeded" }])
    expect(lastUsage(claim)).toMatchObject({
      provider: "replay",
      model: "replay",
      model_calls: 1,
      output_tokens: 12,
      max_save_output_tokens: 12,
    })
    expect(claim.tools.closed).toBe(true)
  })

  it("sends the model's text only as live text, never in agent state, the finish or the logs", async () => {
    const said = "the model said zq7"
    const claim = saving("create_dashboard")
    await play(
      claim,
      "the secret prompt",
      { kind: "investigate" },
      scripted([
        { text: said, calls: [["list_metrics"]] },
        { text: said },
        { text: said },
      ]).make
    )
    expect(claim.reports.map((r) => r.text).filter(Boolean)).toEqual([
      said,
      `\n\n${said}`,
      `\n\n${said}`,
    ])
    const kept = JSON.stringify([
      claim.reports.map((r) => r.agent_state),
      claim.finishes,
      logs,
    ])
    expect(kept).not.toContain("zq7")
    expect(kept).not.toContain("secret prompt")
  })

  it("keeps the run open for writes after a save and finishes on the model's plain answer", async () => {
    const claim = saving("create_dashboard")
    claim.tools.specs = [
      { name: "create_dashboard", description: "", inputSchema: {} },
      {
        name: "pin_observation",
        description: "",
        inputSchema: {},
        readOnly: false,
      },
    ]
    await play(claim, "create then write")
    expect(claim.tools.calls.map((c) => c.name)).toEqual([
      "create_dashboard",
      "pin_observation",
    ])
    expect(outcome(claim)).toEqual([{ attempt: 1, outcome: "succeeded" }])
  })

  it("goes on after a save of a lost attempt with the writes that are left, and commits nothing", async () => {
    const claim = new FakeClaim()
    claim.brief = () => ({ reason: "saved" })
    claim.tools.specs = [
      { name: "create_dashboard", description: "", inputSchema: {} },
      {
        name: "pin_observation",
        description: "",
        inputSchema: {},
        readOnly: false,
      },
    ]
    await play(claim, "pin what is left")
    expect(claim.tools.calls.map((c) => c.name)).toEqual(["pin_observation"])
    expect(reasons(claim)).toEqual([undefined])
    expect(outcome(claim)).toEqual([{ attempt: 1, outcome: "succeeded" }])
  })

  it("finishes a run whose lost attempt saved at once when it has nothing else to write", async () => {
    const claim = new FakeClaim()
    claim.brief = () => ({ reason: "saved" })
    await play(claim, "pin what is left")
    expect(claim.tools.calls).toEqual([])
    expect(lastUsage(claim).model_calls).toBe(0)
    expect(outcome(claim)).toEqual([{ attempt: 1, outcome: "succeeded" }])
  })

  it("commits a finished build and starts again from a fresh brief when the commit restarts it", async () => {
    const claim = new FakeClaim()
    claim.tools.handler = () =>
      Promise.resolve(reply({ meta: meta(null, progress(1)) }))
    claim.brief = (_input, nth) => (nth === 0 ? {} : { build: progress(1) })
    claim.finish = (_input, nth) => ({ restarted: nth === 0 })
    await play(claim, "commit hits a conflict")
    expect(reasons(claim)).toEqual([undefined, "conflict"])
    expect(outcome(claim)).toEqual([
      { attempt: 1, outcome: "succeeded", commit: true },
      { attempt: 1, outcome: "succeeded", commit: true },
    ])
  })

  it("asks once more for panels still pending before it commits", async () => {
    const claim = new FakeClaim()
    claim.tools.handler = () =>
      Promise.resolve(reply({ meta: meta(null, progress(1, 1, 3)) }))
    claim.brief = (_input, nth) =>
      nth === 0 ? {} : { build: progress(1, 1, 3) }
    await play(claim, "panels still pending")
    expect(reasons(claim)).toEqual([undefined, "pending"])
    expect(outcome(claim)).toEqual([
      { attempt: 1, outcome: "succeeded", commit: true },
    ])
    expect(lastUsage(claim).compactions).toBe(1)
  })

  it("nudges once when the model answers with no save, then fails no_tool_call", async () => {
    const claim = await play(new FakeClaim(), "model says nothing")
    expect(reasons(claim)).toEqual([undefined, "no_answer"])
    expect(outcome(claim)).toEqual([
      { attempt: 1, outcome: "failed", failure_code: "no_tool_call" },
    ])
  })

  it("saves a finding listing what the run made when the model stops without one", async () => {
    const claim = new FakeClaim()
    claim.tools.specs = [
      {
        name: "create_observation",
        description: "",
        inputSchema: {},
        readOnly: false,
      },
      { name: "save_answer", description: "", inputSchema: {} },
    ]
    claim.tools.handler = (call) =>
      Promise.resolve(
        call.name === "save_answer"
          ? reply({ meta: meta("finding") })
          : reply({
              content: '{"url":"/o/1"}\n\n<note>pinned</note>',
            })
      )
    await play(claim, "start an observation")
    expect(claim.tools.calls.at(-1)?.args).toMatchObject({
      markdown:
        "Done. This run made what you asked for:\n\n- Create observation: [Checkout latency](/o/1)",
    })
    expect(outcome(claim)).toEqual([{ attempt: 1, outcome: "succeeded" }])
  })

  it("fails when the finding the harness saved does not settle the run", async () => {
    const claim = new FakeClaim()
    claim.tools.specs = [
      {
        name: "create_observation",
        description: "",
        inputSchema: {},
        readOnly: false,
      },
      { name: "save_answer", description: "", inputSchema: {} },
    ]
    await play(claim, "start an observation")
    expect(claim.tools.calls.map((c) => c.name)).toEqual([
      "create_observation",
      "save_answer",
    ])
    expect(outcome(claim)).toEqual([
      { attempt: 1, outcome: "failed", failure_code: "no_tool_call" },
    ])
  })

  it("fails without a finding when the write the run made was refused", async () => {
    const claim = new FakeClaim()
    claim.tools.specs = [
      {
        name: "create_observation",
        description: "",
        inputSchema: {},
        readOnly: false,
      },
      { name: "save_answer", description: "", inputSchema: {} },
    ]
    claim.tools.handler = () => Promise.resolve(reply({ isError: true }))
    await play(claim, "start an observation out of scope")
    expect(claim.tools.calls.map((c) => c.name)).toEqual(["create_observation"])
    expect(outcome(claim)).toEqual([
      { attempt: 1, outcome: "failed", failure_code: "no_tool_call" },
    ])
  })

  it("starts the attempt again when a save restarts the run", async () => {
    const claim = new FakeClaim()
    claim.tools.handler = (_call, nth) =>
      Promise.resolve(reply({ meta: meta(nth === 0 ? "restarted" : "saved") }))
    const { make, seen } = scripted([
      { calls: [["update_panels"]] },
      { calls: [["update_panels"]] },
    ])
    await play(claim, "a save restarts the run", {}, make)
    expect(reasons(claim)).toEqual([undefined, "conflict"])
    expect(seen.starts).toHaveLength(2)
    expect(outcome(claim)).toEqual([{ attempt: 1, outcome: "succeeded" }])
  })

  it("lists the tools again after list_more_tools succeeds", async () => {
    const claim = saving("create_dashboard")
    await play(claim, "widen the tool list")
    expect(claim.tools.listCalls).toBe(2)
    expect(outcome(claim)).toEqual([{ attempt: 1, outcome: "succeeded" }])
  })

  it("renews the session once a save takes it past the renewal size", async () => {
    const claim = new FakeClaim()
    claim.tools.handler = (_call, nth) =>
      Promise.resolve(reply({ meta: meta(null, progress(nth + 1)) }))
    claim.brief = (_input, nth) => (nth === 0 ? {} : { build: progress(nth) })
    await play(claim, "renew the session", { renew: 10 })
    expect(reasons(claim)).toEqual([undefined, "renewed", "renewed"])
    expect(lastUsage(claim)).toMatchObject({ renewals: 2, compactions: 2 })
    expect(outcome(claim)).toEqual([
      { attempt: 1, outcome: "succeeded", commit: true },
    ])
  })

  it.each([
    ["max tokens twice", {}, [undefined, "output_limit"], "output_limit"],
    ["max tokens twice", { intent: "suggest" }, [undefined], "output_limit"],
    ["timeout twice", {}, [undefined, "call_timeout"], "call_timeout"],
    ["model refuses", {}, [undefined], "refused"],
    ["rate limited", {}, [undefined], "rate_limited"],
    ["suggest a panel", { intent: "suggest" }, [undefined], "no_tool_call"],
    [
      "model says nothing",
      { kind: "investigate" },
      [undefined, "no_finding"],
      "no_finding",
    ],
    [
      "model says nothing",
      { kind: "search" },
      [undefined, "no_finding"],
      "no_finding",
    ],
    ["a prompt with no fixture", {}, [undefined], "no_fixture"],
  ] satisfies Array<[string, Extra, unknown[], string]>)(
    "fails %j %j with briefs %j and %s",
    async (prompt, extra, briefs, code) => {
      const claim = await play(new FakeClaim(), prompt, extra)
      expect<unknown[]>(reasons(claim)).toEqual(briefs)
      expect<unknown[]>(outcome(claim)).toEqual([
        { attempt: 1, outcome: "failed", failure_code: code },
      ])
    }
  )

  it("ends the run as provider_auth, with no brief and no key in its finish", async () => {
    const claim = new FakeClaim()
    const { make } = scripted([
      new CallError("anthropic", "provider_auth", 401, false, {
        type: "authentication_error",
        providerMessage: "invalid x-api-key sk-test-secret",
      }),
    ])
    await play(claim, "the key expired", {}, make)
    expect(outcome(claim)).toEqual([
      { attempt: 1, outcome: "failed", failure_code: "provider_auth" },
    ])
    expect(JSON.stringify(claim.finishes)).not.toContain("sk-test-secret")
  })

  it("compacts after one call timeout and goes on", async () => {
    const claim = await play(saving("create_dashboard"), "timeout once")
    expect(reasons(claim)).toEqual([undefined, "call_timeout"])
    expect(lastUsage(claim)).toMatchObject({
      failed_calls: 1,
      compactions: 1,
    })
    expect(outcome(claim)).toEqual([{ attempt: 1, outcome: "succeeded" }])
    expect(logs.find((l) => l.includes("llm call finished"))).toContain(
      '"failure_code":"call_timeout"'
    )
  })

  it("fails the run with the guard's code when the model keeps reading", async () => {
    const claim = await play(new FakeClaim(), "harness keeps reading")
    expect(outcome(claim)).toEqual([
      { attempt: 1, outcome: "failed", failure_code: "no_progress" },
    ])
    expect(claim.tools.calls).toHaveLength(2)
    expect(steps(claim).map((s) => s.message)).toEqual([
      "Refused list_metrics: the same read was asked 3 times",
      "Refused list_metrics: the same read was asked 3 times",
      "Stopped: the same read was asked 3 times",
    ])
  })

  it("fails model_call_limit before a call past the offer's limit, counting failed calls", async () => {
    const { make } = scripted([
      new CallError("anthropic", "call_timeout"),
      { calls: [["list_metrics"]] },
      { calls: [["create_dashboard"]] },
    ])
    const claim = await play(
      new FakeClaim(),
      "p",
      { agent: { max_model_calls: 2 } },
      make
    )
    expect(outcome(claim)).toEqual([
      { attempt: 1, outcome: "failed", failure_code: "model_call_limit" },
    ])
    expect(lastUsage(claim)).toMatchObject({ model_calls: 1, failed_calls: 1 })
  })
})

describe("the run's claim", () => {
  it("names the claim epoch in every claim call", async () => {
    const claim = await play(saving("create_dashboard"), "create happy path", {
      claim_epoch: 3,
    })
    expect(
      [...claim.briefs, ...claim.reports, ...claim.finishes].map(
        (input) => input.claim_epoch
      )
    ).toEqual([3, 3, 3, 3])
  })

  it("takes the build progress a report answers with", async () => {
    const claim = new FakeClaim()
    claim.report = () => ({ build: progress(2) })
    await play(claim, "p", {}, scripted([{ text: "done" }]).make)
    expect(outcome(claim)).toEqual([
      { attempt: 1, outcome: "succeeded", commit: true },
    ])
  })

  it("fails internal when the session cannot compact", async () => {
    const { make } = scripted([new CallError("anthropic", "call_timeout")])
    const failing: SessionFactory = async (settings, start, signal) => {
      const session = await make(settings, start, signal)
      return {
        next: (results, io) => session.next(results, io),
        compact: () => Promise.reject(new SessionError("broken history")),
        save: () => session.save(),
        restore: (state) => session.restore(state),
      }
    }
    const claim = await play(new FakeClaim(), "p", {}, failing)
    expect(outcome(claim)).toEqual([
      { attempt: 1, outcome: "failed", failure_code: "internal" },
    ])
  })

  it("stops quietly when the harness shuts down during a tool call", async () => {
    const controller = new AbortController()
    const claim = new FakeClaim()
    claim.tools.handler = () => {
      controller.abort()
      return Promise.reject(new Error("aborted"))
    }
    await play(
      claim,
      "p",
      {},
      scripted([{ calls: [["list_metrics"]] }]).make,
      controller.signal
    )
    expect(claim.finishes).toEqual([])
    expect(claim.tools.closed).toBe(true)
  })

  it("a finished run leaves no listener on the shutdown signal", async () => {
    const shutdown = new AbortController()
    const adds = spyOn(shutdown.signal, "addEventListener")
    const removes = spyOn(shutdown.signal, "removeEventListener")
    const abortListeners = (calls: unknown[][]) =>
      calls.filter(([type]) => type === "abort").map(([, listener]) => listener)
    const claim = await play(
      saving("create_dashboard"),
      "p",
      {},
      scripted([{ calls: [["create_dashboard"]] }, { text: "done" }]).make,
      shutdown.signal
    )
    const added = abortListeners(adds.mock.calls)
    const removed = abortListeners(removes.mock.calls)
    expect(claim.finishes).toHaveLength(1)
    expect(added).not.toEqual([])
    expect(added.filter((listener) => !removed.includes(listener))).toEqual([])
  })
})

describe("an investigation", () => {
  it("reports the task type before it lists the tools", async () => {
    const claim = new FakeClaim()
    let listedBeforeReport: number | undefined
    claim.report = () => {
      listedBeforeReport ??= claim.tools.listCalls
      return {}
    }
    claim.brief = () => ({ brief: brief("investigate-triage-ledger-facts") })
    await play(
      claim,
      "why did checkout fail",
      { kind: "investigate" },
      scripted([{ text: "x" }, { text: "y" }]).make
    )
    expect(listedBeforeReport).toBe(0)
    expect(claim.reports[0]).toMatchObject({
      task: "incident",
      steps: [
        {
          phase: "discover",
          status: "ok",
          message: "Routed the question to the incident task type",
        },
      ],
    })
    expect(claim.reports.slice(1).map((r) => r.task)).not.toContain("incident")
  })

  it("finishes on a finding the server settles", async () => {
    const claim = new FakeClaim()
    claim.tools.handler = (call) =>
      Promise.resolve(
        call.name === "save_answer" ? reply({ meta: meta("finding") }) : reply()
      )
    await play(claim, "investigate the spike", { kind: "investigate" })
    expect(claim.tools.calls.map((c) => c.name)).toEqual([
      "query_range",
      "save_answer",
    ])
    expect(outcome(claim)).toEqual([{ attempt: 1, outcome: "succeeded" }])
  })

  it("refuses every read once the server asks to conclude", async () => {
    const claim = new FakeClaim()
    claim.report = () => ({ conclude: true })
    claim.tools.handler = (call) =>
      Promise.resolve(
        call.name === "save_answer" ? reply({ meta: meta("finding") }) : reply()
      )
    const { make, seen } = scripted([
      { calls: [["query_range", { query: "up" }]] },
      { calls: [["save_answer", { markdown: "m" }]] },
    ])
    await play(claim, "p", { kind: "investigate" }, make)
    expect(claim.tools.calls.map((c) => c.name)).toEqual(["save_answer"])
    expect(seen.results[1]?.[0]?.isError).toBe(true)
    expect(steps(claim).map((s) => s.message)).toContain(
      "Refused query_range: the requester asked the run to conclude"
    )
  })

  it("sweeps the shared datasources once before the first model call and never offers the sweep's tool", async () => {
    const claim = new FakeClaim()
    claim.tools.specs = [
      { name: "read_series", description: "", inputSchema: {} },
      { name: "save_answer", description: "", inputSchema: {} },
    ]
    claim.brief = () => ({ brief: brief("investigate-triage-ledger-facts") })
    const { make, seen } = scripted([{ text: "nothing" }])
    await play(
      claim,
      "why did checkout fail",
      { kind: "investigate", agent: { brief_sweep: true } },
      make
    )
    const sweep = claim.tools.calls.filter((c) => c.hints?.sweep === true)
    expect(sweep.length).toBeGreaterThan(0)
    expect(sweep.every((c) => c.turn === undefined)).toBe(true)
    expect(seen.tools[0]).toEqual(["save_answer"])
    expect(steps(claim).map((s) => s.phase)).toContain("query")
    expect(seen.starts[0]?.system).not.toBe("")
  })

  it("neither routes nor sweeps again when it resumes from stored agent state", async () => {
    const first = new FakeClaim()
    first.brief = () => ({ brief: brief("investigate-triage-ledger-facts") })
    await play(
      first,
      "why did checkout fail",
      { kind: "investigate", agent: { brief_sweep: true } },
      scripted([{ text: "nothing" }, { text: "still nothing" }]).make
    )
    const stored = first.reports.find((r) => r.agent_state)?.agent_state
    expect(stored).toBeDefined()

    const second = new FakeClaim()
    second.brief = () => ({
      brief: brief("investigate-triage-ledger-facts"),
      agent_state: { ...stored },
    })
    await play(
      second,
      "why did checkout fail",
      { kind: "investigate", agent: { brief_sweep: true } },
      scripted([{ text: "nothing" }, { text: "still nothing" }]).make
    )
    expect(second.tools.calls.filter((c) => c.hints?.sweep)).toEqual([])
    expect(steps(second)).toEqual([])
  })

  it("says that a continued investigation resumed where it stopped", async () => {
    const first = new FakeClaim()
    await play(
      first,
      "keep going",
      { kind: "investigate" },
      scripted([{ text: "x" }, { text: "y" }]).make
    )
    const stored = first.reports.find((r) => r.agent_state)?.agent_state
    const claim = new FakeClaim()
    claim.brief = () => ({
      brief: brief("continue-investigate"),
      agent_state: { ...stored, continued: true },
    })
    await play(
      claim,
      "keep going",
      { kind: "investigate" },
      scripted([{ text: "x" }, { text: "y" }]).make
    )
    expect(steps(claim)[0]).toEqual({
      phase: "stage",
      status: "ok",
      message:
        "Resumed where the earlier run stopped; the ledger and the reads so far are kept",
    })
  })

  it("reports the loop's stage and hypothesis ledger in usage", async () => {
    const claim = new FakeClaim()
    claim.brief = () => ({ brief: brief("investigate-triage-ledger-facts") })
    claim.tools.specs = [
      { name: "note_hypotheses", description: "", inputSchema: {} },
      { name: "save_answer", description: "", inputSchema: {} },
    ]
    await play(
      claim,
      "why did checkout fail",
      { kind: "investigate", agent: { loop: true } },
      scripted([
        {
          calls: [
            [
              "note_hypotheses",
              {
                hypotheses: [
                  { id: "h1", text: "a bad deploy", status: "open" },
                ],
              },
            ],
          ],
        },
        { text: "x" },
        { text: "y" },
      ]).make
    )
    const usage = lastUsage(claim)
    expect(usage).toMatchObject({
      focus: "h1",
      hypotheses: [{ id: "h1", text: "a bad deploy", status: "open" }],
    })
    expect(usage.stage).toBeDefined()
  })

  it("records a resumed investigation without extra calls as resumed", async () => {
    const first = new FakeClaim()
    await play(
      first,
      "p",
      { kind: "investigate" },
      scripted([{ text: "x" }, { text: "y" }]).make
    )
    const stored = first.reports.find((r) => r.agent_state)?.agent_state
    const claim = new FakeClaim()
    claim.brief = () => ({ agent_state: { ...stored, continued: true } })
    await play(
      claim,
      "p",
      { kind: "investigate" },
      scripted([{ text: "x" }, { text: "y" }]).make
    )
    expect(steps(claim)).toMatchObject([{ phase: "stage", status: "ok" }])
    expect(steps(claim)[0]).not.toHaveProperty("budget")
  })

  it("records discovered names in the digest it stores", async () => {
    const claim = new FakeClaim()
    claim.tools.handler = (call) =>
      Promise.resolve(
        call.name === "list_metrics"
          ? reply({
              meta: {
                settled: null,
                build: null,
                call: {
                  edits: null,
                  refusal: null,
                  unchecked: null,
                  discovered: {
                    datasource: "prom",
                    of: "metrics",
                    names: ["up"],
                  },
                  ranges: [],
                },
              },
            })
          : reply({ meta: meta("finding") })
      )
    await play(
      claim,
      "p",
      { kind: "investigate" },
      scripted([
        { calls: [["list_metrics", { datasource: "prom" }]] },
        { calls: [["save_answer", { markdown: "m" }]] },
      ]).make
    )
    const digest = claim.reports
      .map((r) => r.agent_state?.session)
      .filter((s) => s !== undefined)
      .at(-1)
    expect(digest).toMatchObject({
      digest: [{ datasource: "prom", of: "metrics", names: ["up"] }],
    })
  })

  it.each([
    {
      kind: "investigate",
      reads: 100,
      save: "save_answer",
      settled: "finding",
    },
    { kind: "build", reads: 40, save: "create_dashboard", settled: "saved" },
  ] as const)(
    "lets a run of kind $kind make $reads different reads before it saves",
    async ({ kind, reads, save, settled }) => {
      const claim = new FakeClaim()
      claim.tools.handler = ({ name }, nth) =>
        Promise.resolve(
          name === save
            ? reply({ meta: meta(settled) })
            : reply({ content: JSON.stringify({ value: nth }) })
        )
      await play(
        claim,
        "why did checkout fail",
        { kind },
        scripted([
          ...Array.from({ length: reads }, (_, n): Step => ({
            calls: [["query_range", { query: `x${n}` }]],
          })),
          { calls: [[save, { markdown: "m" }]] },
        ]).make
      )
      expect(claim.tools.calls).toHaveLength(reads + 1)
      expect(outcome(claim)).toEqual([{ attempt: 1, outcome: "succeeded" }])
    }
  )

  it("still cites a figure its hypotheses name after the stored state outgrew what the server takes", async () => {
    const investigating = {
      kind: "investigate",
      agent: { grounding: "enforce" as const },
    }
    const first = new FakeClaim()
    first.tools.handler = ({ name }, n) =>
      Promise.resolve(
        reply({
          content:
            name === "note_hypotheses"
              ? "{}"
              : JSON.stringify({
                  op: "total",
                  query: `sum(x${n})`,
                  from: "2026-11-20T09:00:00Z",
                  to: "2026-11-20T11:00:00Z",
                  values: Array.from({ length: 120 }, (_, i) => ({
                    value: 7001 + n * 120 + i,
                  })),
                }),
        })
      )
    const read = (n: number): Step => ({
      calls: [["measure_aggregate", { query: `x${n}` }]],
    })
    const noted: Step = {
      calls: [
        [
          "note_hypotheses",
          {
            hypotheses: [
              {
                id: "h1",
                text: "the pool is full",
                status: "supported",
                evidence: ["{{f1}} checkouts failed"],
              },
            ],
          },
        ],
      ],
    }
    await play(
      first,
      "why did checkout fail",
      investigating,
      scripted([
        read(0),
        noted,
        ...Array.from({ length: 80 }, (_, n) => read(n + 1)),
      ]).make
    )
    const states = first.reports.flatMap((r) => r.agent_state ?? [])
    for (const state of states) {
      expect(Buffer.byteLength(JSON.stringify(state))).toBeLessThanOrEqual(
        maxAgentStateBytes
      )
    }

    const second = new FakeClaim()
    second.brief = () => ({ agent_state: { ...states.at(-1) } })
    second.tools.handler = () =>
      Promise.resolve(reply({ meta: meta("finding") }))
    await play(
      second,
      "why did checkout fail",
      investigating,
      scripted([
        {
          calls: [
            [
              "save_answer",
              { title: "Failures", markdown: "Checkout failed {{f1}} times." },
            ],
          ],
        },
      ]).make
    )
    expect(second.tools.calls[0]?.args["markdown"]).toBe(
      "Checkout failed 7001 times."
    )
  }, 30_000)

  it("answers a tool call that could not complete and goes on", async () => {
    const claim = new FakeClaim()
    claim.tools.handler = (call) =>
      call.name === "list_metrics"
        ? Promise.reject(new Error("connection reset"))
        : Promise.resolve(reply({ meta: meta("finding") }))
    const { make, seen } = scripted([
      { calls: [["list_metrics"]] },
      { calls: [["save_answer", { markdown: "m" }]] },
    ])
    await play(claim, "p", { kind: "investigate" }, make)
    expect(seen.results[1]?.[0]?.content).toContain("tool_unavailable")
    expect(outcome(claim)).toEqual([{ attempt: 1, outcome: "succeeded" }])
  })

  it("offers run_code in Code Mode and never in a build", async () => {
    const specs = [
      { name: "list_metrics", description: "", inputSchema: {} },
      { name: "save_answer", description: "", inputSchema: {} },
    ]
    const investigate = new FakeClaim()
    investigate.tools.specs = specs
    const a = scripted([
      { calls: [["list_metrics"]] },
      { text: "x" },
      { text: "y" },
    ])
    await play(
      investigate,
      "p",
      { kind: "investigate", agent: { code_mode: true } },
      a.make
    )
    const build = new FakeClaim()
    build.tools.specs = [
      ...specs,
      { name: "run_code", description: "", inputSchema: {} },
    ]
    const b = scripted([{ text: "x" }, { text: "y" }])
    await play(build, "p", { agent: { code_mode: true } }, b.make)
    expect(a.seen.tools[0]).toEqual(["list_metrics", "save_answer", "run_code"])
    expect(b.seen.tools[0]).toEqual(["list_metrics", "save_answer"])
  })
})

describe("the model and effort of a claimed run", () => {
  it("builds the session from them and reports them in usage", async () => {
    const claim = saving("create_dashboard")
    const { make } = scripted([{ calls: [["create_dashboard"]] }])
    const built: Array<[string, string]> = []
    const perRun: SessionFactory = (settings, start, signal) => {
      built.push([settings.model, settings.effort])
      return make(settings, start, signal)
    }
    await runLoop(
      claim,
      {
        ...claimed("p"),
        model: {
          ...claimed("p").model,
          provider: "anthropic",
          model: "claude-haiku-5-5",
          effort: "low",
        },
      },
      perRun,
      new AbortController().signal,
      options
    )
    expect(built).toEqual([["claude-haiku-5-5", "low"]])
    expect(lastUsage(claim)).toMatchObject({
      provider: "anthropic",
      model: "claude-haiku-5-5",
      effort: "low",
    })
  })

  it("reports no effort when the claimed run has none", async () => {
    const claim = await play(saving("create_dashboard"), "create happy path")
    expect(lastUsage(claim).effort).toBeUndefined()
  })

  it("plays a replay run the same whatever model and effort it carries", async () => {
    const claim = saving("create_dashboard")
    await runLoop(
      claim,
      {
        ...claimed("create happy path"),
        model: {
          ...claimed("create happy path").model,
          model: "any-model",
          effort: "high",
        },
      },
      factory,
      new AbortController().signal,
      options
    )
    expect(outcome(claim)).toEqual([{ attempt: 1, outcome: "succeeded" }])
    expect(lastUsage(claim)).toMatchObject({
      provider: "replay",
      model: "any-model",
      effort: "high",
    })
  })
})

describe("the run's usage", () => {
  it("adds every turn's tokens, a failed call's spend and its retries", async () => {
    const spent = new CallError("anthropic", "call_timeout")
    spent.spent = {
      inputTokens: 100,
      outputTokens: 1,
      cacheReadTokens: 2,
      cacheWriteTokens: 3,
    }
    const claim = saving("create_dashboard")
    const { make, seen } = scripted([
      {
        calls: [["list_metrics"]],
        usage: { inputTokens: 10, outputTokens: 20, cacheReadTokens: 5 },
        attempts: 3,
      },
      spent,
      {
        calls: [["create_dashboard"]],
        usage: { inputTokens: 1, outputTokens: 50, cacheWriteTokens: 7 },
      },
    ])
    await runLoop(
      claim,
      {
        ...claimed("p"),
        model: { ...claimed("p").model, provider: "anthropic", model: "" },
      },
      make,
      new AbortController().signal,
      options
    )
    expect(lastUsage(claim)).toMatchObject({
      provider: "anthropic",
      model: "anthropic",
      input_tokens: 111,
      output_tokens: 71,
      cache_read_tokens: 7,
      cache_write_tokens: 10,
      model_calls: 2,
      failed_calls: 1,
      retries: 2,
      compactions: 1,
      max_save_output_tokens: 50,
    })
    expect(seen.compactions).toEqual([
      {
        message: "",
        tailTurns: 4,
        tailBytes: 32 << 10,
        resultBytes: 2 << 10,
      },
    ])
    expect(seen.results[2]).toHaveLength(1)
    expect(seen.starts[0]?.pruning).toEqual({
      keepTurns: 4,
      stepBytes: 64 << 10,
    })
  })

  it("reports each model message's text once, dropping text from a retried attempt", async () => {
    const claim = saving("create_dashboard")
    const { make } = scripted([
      (io) => {
        io.onText("first try")
        io.onAttempt()
        io.onText("looking")
        return Promise.resolve({
          turn: {
            text: "looking",
            toolCalls: [{ id: "a", name: "list_metrics", input: "{}" }],
            stop: "tool_use",
            usage: {
              inputTokens: 0,
              outputTokens: 0,
              cacheReadTokens: 0,
              cacheWriteTokens: 0,
              calls: 1,
            },
          },
          attempts: 2,
        })
      },
      { text: "saving", calls: [["create_dashboard"]] },
    ])
    await play(claim, "p", {}, make)
    expect(claim.reports.map((r) => r.text).join("")).toBe("looking\n\nsaving")
  })
})

describe("a run the server ends", () => {
  it("finishes failed when the server is canceling it", async () => {
    const claim = new FakeClaim()
    claim.report = () => ({ stop: true, state: "canceling" })
    await play(claim, "p", {}, scripted([{ calls: [["list_metrics"]] }]).make)
    expect(outcome(claim)).toEqual([{ attempt: 1, outcome: "failed" }])
    expect(claim.tools.calls).toEqual([])
  })

  it("stops quietly when the run was canceled or a save ended it", async () => {
    const canceled = new FakeClaim()
    canceled.report = () => ({ stop: true, state: "canceled" })
    await play(canceled, "p", {}, scripted([{ text: "x" }]).make)

    const ended = new FakeClaim()
    ended.tools.handler = () => Promise.resolve(reply({ meta: meta("ended") }))
    await play(
      ended,
      "p",
      {},
      scripted([{ calls: [["create_dashboard"]] }]).make
    )
    expect([...canceled.finishes, ...ended.finishes]).toEqual([])
  })

  it("stops quietly when the run is no longer ours", async () => {
    const claim = new FlakyClaim()
    claim.briefFailures = [notYourRun()]
    await play(claim, "p")
    expect(claim.finishes).toEqual([])
    expect(claim.tools.closed).toBe(true)
  })

  it("stops quietly when the harness shuts down", async () => {
    const controller = new AbortController()
    controller.abort()
    const claim = await play(
      new FakeClaim(),
      "create happy path",
      {},
      factory,
      controller.signal
    )
    expect(claim.finishes).toEqual([])
  })

  it.each([
    ["brief", briefUnavailableMessage],
    ["tools", toolsUnavailableMessage],
  ])(
    "fails with a message when the %s cannot be loaded",
    async (what, message) => {
      const claim = new FlakyClaim()
      const failure = new McpHttpError(503, "unavailable")
      if (what === "brief") {
        claim.briefFailures = [failure]
      } else {
        claim.tools.listFailures = [failure, failure]
      }
      await play(claim, "create happy path")
      expect(outcome(claim)).toEqual([
        { attempt: 1, outcome: "failed", message },
      ])
      expect(claim.tools.listCalls).toBe(what === "brief" ? 0 : 2)
    }
  )

  it("fails internal on a brief error it cannot retry", async () => {
    const claim = new FlakyClaim()
    claim.briefFailures = [new ToolError("invalid_request", "bad")]
    await play(claim, "p")
    expect(outcome(claim)).toEqual([
      { attempt: 1, outcome: "failed", failure_code: "internal" },
    ])
    expect(logs.find((l) => l.includes("run failed"))).toContain(
      '"error_code":"invalid_request"'
    )
  })

  it("logs a finish that fails and does not throw", async () => {
    const claim = new FakeClaim()
    claim.finishRun = () => Promise.reject(new ToolError("conflict", "late"))
    await play(claim, "suggest a panel", { intent: "suggest" })
    expect(logs.find((l) => l.includes("finish_run failed"))).toContain(
      '"error_code":"conflict"'
    )
  })

  it("sends the steps it holds before finishing, even if that report fails", async () => {
    const claim = new FakeClaim()
    claim.reportError = (input) =>
      input.steps !== undefined &&
      input.usage !== undefined &&
      claim.reports.length > 4
        ? new ToolError("invalid_request", "x")
        : undefined
    await play(claim, "harness keeps reading")
    expect(outcome(claim)).toEqual([
      { attempt: 1, outcome: "failed", failure_code: "no_progress" },
    ])
    expect(
      logs.some((l) => l.includes("the agent's steps were not reported"))
    ).toBe(true)
  })
})

describe("run helpers", () => {
  it("lists a failed call's provider details without empty fields", () => {
    const error = new CallError("openai", "rate_limited", 429, false, {
      type: "rate_limit",
      requestId: "req_1",
      retryAfterMs: 2500,
      providerMessage: "slow down",
    })
    expect(failedCallFields(error)).toEqual({
      provider: "openai",
      status: 429,
      failure_code: "rate_limited",
      provider_error_type: "rate_limit",
      request_id: "req_1",
      retry_after: "2.5",
      provider_error_message: "slow down",
    })
    expect(
      failedCallFields(new CallError("anthropic", "call_timeout", 0, true))
    ).toEqual({
      provider: "anthropic",
      status: 0,
      failure_code: "call_timeout",
      idle_timeout: true,
    })
  })

  it("widens only on a list_more_tools call that succeeded", () => {
    const calls = [{ id: "a", name: "list_more_tools", input: "{}" }]
    const ok = [{ callId: "a", content: "", isError: false, prunable: true }]
    expect(widened(calls, ok)).toBe(true)
    expect(widened(calls, [{ ...ok[0]!, isError: true }])).toBe(false)
    expect(widened(calls, [])).toBe(false)
  })
})
