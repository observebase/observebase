import {
  afterEach,
  beforeEach,
  describe,
  expect,
  it,
  jest,
  spyOn,
} from "bun:test"
import { McpHttpError } from "../src/mcp/errors"
import {
  type BuildProgress,
  type ReportedStep,
  ToolError,
  type Usage,
} from "../src/protocol"
import {
  type Clock,
  Reporter,
  RunEnded,
  chunkText,
  maxTextCodePoints,
} from "../src/reporter"
import { FakeClaim, notYourRun, progress } from "./harness"

const runId = "11111111-1111-4111-8111-111111111111"

const usage: Usage = {
  provider: "replay",
  model: "replay",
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
  jest.useRealTimers()
})

function setup(clock?: Clock, signal = new AbortController().signal) {
  const claim = new FakeClaim()
  const events = {
    builds: [] as BuildProgress[],
    ended: [] as RunEnded[],
    concluded: 0,
  }
  const reporter = new Reporter(
    claim,
    { run_id: runId, attempt: 2 },
    {
      heartbeatMs: 5_000,
      textFlushMs: 1_000,
      usageRetryMs: [0],
      usageBudgetMs: 60_000,
      ...(clock === undefined ? {} : { clock }),
    },
    {
      onBuild: (b) => events.builds.push(b),
      onEnd: (e) => events.ended.push(e),
      onConclude: () => {
        events.concluded++
      },
    },
    signal
  )
  return { claim, reporter, events }
}

function sentTexts(claim: FakeClaim) {
  return claim.reports.map((r) => r.text)
}

describe("the reporter", () => {
  it("sends the first text chunk, the notes and the usage together and the rest after", async () => {
    const { claim, reporter } = setup()
    const long = "é".repeat(maxTextCodePoints + 2)
    reporter.startMessage()
    reporter.push(long)
    const steps: ReportedStep[] = Array.from({ length: 25 }, (_, i) => ({
      phase: "query",
      status: "ok",
      message: `step ${i}`,
    }))
    await reporter.report(usage, {
      steps,
      task: "logs",
      agent_state: { session: { version: 1 } },
    })
    expect(
      claim.reports.map((r) => ({
        text: r.text?.length,
        usage: r.usage !== undefined,
        steps: r.steps?.length,
        task: r.task,
        state: r.agent_state !== undefined,
      }))
    ).toEqual([
      {
        text: maxTextCodePoints,
        usage: true,
        steps: 20,
        task: "logs",
        state: true,
      },
      { text: undefined, usage: true, steps: 5, task: undefined, state: false },
      {
        text: 2,
        usage: false,
        steps: undefined,
        task: undefined,
        state: false,
      },
    ])
    expect(claim.reports[0]).toMatchObject({ run_id: runId, attempt: 2 })
  })

  it("separates model messages with a blank line and drops the text of a retried attempt", async () => {
    const { claim, reporter } = setup()
    reporter.startMessage()
    reporter.push("first")
    reporter.startMessage()
    reporter.push("lost attempt")
    reporter.restartMessage()
    reporter.push("")
    reporter.push("second")
    await reporter.flush()
    reporter.startMessage()
    reporter.restartMessage()
    reporter.push("third")
    await reporter.flush()
    expect(sentTexts(claim)).toEqual(["first\n\nsecond", "\n\nthird"])
  })

  it("keeps the separator after text that was already sent when an attempt restarts", async () => {
    const { claim, reporter } = setup()
    reporter.startMessage()
    reporter.push("one")
    await reporter.flush()
    reporter.startMessage()
    reporter.push("partial")
    await reporter.flush()
    reporter.restartMessage()
    reporter.push("two")
    await reporter.flush()
    expect(sentTexts(claim)).toEqual(["one", "\n\npartial", "\n\ntwo"])
  })

  it("flushes pushed text after the flush interval", async () => {
    jest.useFakeTimers()
    const { claim, reporter } = setup()
    reporter.startMessage()
    reporter.push("hello")
    reporter.push(" world")
    expect(claim.reports).toEqual([])
    jest.advanceTimersByTime(1_000)
    await Promise.resolve()
    expect(sentTexts(claim)).toEqual(["hello world"])
  })

  it("beats on its interval until stopped", async () => {
    jest.useFakeTimers()
    const { claim, reporter } = setup()
    reporter.startHeartbeat()
    jest.advanceTimersByTime(5_000)
    await Promise.resolve()
    expect(claim.reports).toEqual([{ run_id: runId, attempt: 2 }])
    jest.advanceTimersByTime(5_000)
    await Promise.resolve()
    expect(claim.reports).toHaveLength(2)
    reporter.stop()
    jest.advanceTimersByTime(60_000)
    await Promise.resolve()
    expect(claim.reports).toHaveLength(2)
  })

  it("sends one beat at a time", async () => {
    const { claim, reporter } = setup()
    await Promise.all([reporter.beat(), reporter.beat()])
    expect(claim.reports).toHaveLength(1)
  })

  it("hands on the build progress and the conclude request", async () => {
    const { claim, reporter, events } = setup()
    claim.report = () => ({ build: progress(2), conclude: true })
    await reporter.report(usage)
    expect(events.builds).toEqual([progress(2)])
    expect(events.concluded).toBe(1)
  })

  it("ends the run once when the server says stop", async () => {
    const { claim, reporter, events } = setup()
    claim.report = () => ({ stop: true, state: "canceling" })
    await expect(reporter.report(usage)).rejects.toThrow(RunEnded)
    await expect(reporter.report(usage)).rejects.toMatchObject({
      state: "canceling",
    })
    await reporter.beat()
    expect(events.ended.map((e) => e.state)).toEqual(["canceling"])
    expect(claim.reports).toHaveLength(1)
  })

  it("treats not_your_run as a lost lease and stops sending", async () => {
    const { claim, reporter, events } = setup()
    claim.reportError = () => notYourRun()
    await reporter.beat()
    expect(events.ended.map((e) => e.state)).toEqual(["lost"])
    reporter.push("late text")
    await reporter.flush()
    expect(claim.reports).toHaveLength(1)
    await expect(reporter.report(usage)).rejects.toMatchObject({
      state: "lost",
    })
  })

  it("loses the lease when the clock passes the lease end without a report", async () => {
    let wall = 1_000_000
    let mono = 0
    const clock: Clock = { wall: () => wall, monotonic: () => mono }
    const { claim, reporter, events } = setup(clock)
    claim.report = () => ({
      lease_until: new Date(10_000).toISOString(),
      server_time: new Date(0).toISOString(),
    })
    await reporter.report(usage)
    mono = 9_999
    wall += 9_999
    await reporter.beat()
    expect(events.ended).toEqual([])
    mono = 9_999 + 10_000
    await expect(reporter.report(usage)).rejects.toMatchObject({
      state: "lost",
    })
    expect(logs.some((l) => l.includes("lease lapsed"))).toBe(true)
  })

  it("measures the lease against its own clock when the server sends no time", async () => {
    let mono = 50
    const clock: Clock = { wall: () => 1_000, monotonic: () => mono }
    const { claim, reporter } = setup(clock)
    claim.report = () => ({ lease_until: new Date(3_000).toISOString() })
    await reporter.report(usage)
    mono = 2_049
    await reporter.report(usage)
    claim.report = () => ({ lease_until: "not a time" })
    await reporter.report(usage)
    mono = 4_049
    await expect(reporter.report(usage)).rejects.toThrow(RunEnded)
  })

  it("retries a report it can retry and logs a beat or flush that fails", async () => {
    const { claim, reporter } = setup()
    claim.reportError = (_input, nth) =>
      nth === 0 ? new McpHttpError(503, "busy") : undefined
    await reporter.report(usage)
    expect(claim.reports).toHaveLength(2)

    claim.reportError = () => new ToolError("invalid_request", "bad")
    await reporter.beat()
    reporter.push("x")
    await reporter.flush()
    await expect(reporter.report(usage)).rejects.toThrow(ToolError)
    expect(
      logs.filter((l) => /lease report failed|live text report failed/.test(l))
    ).toHaveLength(2)
  })

  it("logs nothing about failed reports once the harness is shutting down", async () => {
    const controller = new AbortController()
    const { claim, reporter } = setup(undefined, controller.signal)
    controller.abort()
    claim.reportError = () => new ToolError("invalid_request", "bad")
    await reporter.beat()
    expect(logs).toEqual([])
  })

  it("splits text by code points", () => {
    expect(chunkText("", 3)).toEqual([])
    expect(chunkText("a😀bcd", 2)).toEqual(["a😀", "bc", "d"])
  })
})
