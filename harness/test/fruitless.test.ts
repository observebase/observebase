import { describe, expect, it } from "bun:test"
import { readFileSync } from "node:fs"
import { join } from "node:path"
import { Guard, toolPhase } from "../src/guard"
import { bringsNew, noResults } from "../src/guard/results"
import { agentSettings, runBrief } from "../src/protocol"
import { runLoop } from "../src/run"
import type { SessionFactory } from "../src/session/types"
import { claimed, FakeClaim, fixtureDir, reply } from "./harness"

const lastTurn = 60
const empty = JSON.stringify({ empty: true, series: [] })

function investigation() {
  const file = join(fixtureDir, "brief", "investigate-triage-ledger-facts.json")
  const { brief } = JSON.parse(readFileSync(file, "utf8")) as { brief: object }
  return runBrief.parse(brief)
}

async function neverSaves(
  kind: "investigate" | "build",
  resultOf: (turn: number) => string
) {
  const claim = new FakeClaim()
  if (kind === "investigate") {
    claim.brief = () => ({ brief: investigation() })
  }
  claim.tools.specs = ["query_range", "save_answer", "create_dashboard"].map(
    (name) => ({
      name,
      description: "",
      inputSchema: {},
      readOnly: name === "query_range",
    })
  )
  let turns = 0
  const heard: string[] = []
  claim.tools.handler = () =>
    Promise.resolve(reply({ content: resultOf(turns) }))
  const make: SessionFactory = () =>
    Promise.resolve({
      compact: () => Promise.resolve(),
      save: () => ({}),
      restore: () => undefined,
      next: (results) => {
        heard.push(JSON.stringify(results ?? ""))
        turns++
        if (turns > lastTurn) {
          throw new Error("the script is over")
        }
        return Promise.resolve({
          attempts: 1,
          turn: {
            text: "",
            stop: "tool_use" as const,
            toolCalls: [
              {
                id: `c${turns}`,
                name: "query_range",
                input: JSON.stringify({
                  datasource: "prom",
                  query: `rate(x${turns}[5m])`,
                }),
              },
            ],
            usage: {
              inputTokens: 0,
              outputTokens: 0,
              cacheReadTokens: 0,
              cacheWriteTokens: 0,
              calls: 1,
            },
          },
        })
      },
    })
  await runLoop(
    claim,
    claimed("why is checkout slow", { kind, agent: { loop: true } }),
    make,
    new AbortController().signal,
    { heartbeatMs: 1e6 }
  )
  return {
    turns,
    heard,
    reads: claim.tools.calls.filter((c) => c.name === "query_range").length,
    finish: claim.finishes.at(-1),
    steps: claim.reports.flatMap((r) => r.steps ?? []).map((s) => s.message),
  }
}

describe("reads that find nothing new", () => {
  it("are named after 5 turns and make an investigation save after 10", async () => {
    const run = await neverSaves("investigate", () => empty)
    const told = run.heard.findIndex((h) => h.includes("Your last 5 turns"))
    const concluded = run.heard.findIndex((h) =>
      h.includes("Stop reading and call save_answer")
    )
    expect([told, concluded, run.reads]).toEqual([5, 10, 10])
    expect(run.turns).toBe(12)
    expect(run.steps).toContain(
      "Saving the answer now: 10 turns of reads in a row found nothing new"
    )
    expect(run.finish).toMatchObject({ failure_code: "nothing_new" })
  })

  it("end a build after 10 turns", async () => {
    const run = await neverSaves("build", () => empty)
    expect(run.turns).toBe(10)
    expect(run.steps).toContain(
      "Stopped: 10 turns of reads in a row found nothing new"
    )
    expect(run.finish).toMatchObject({ failure_code: "nothing_new" })
  })

  it("count again from a read that finds something", async () => {
    const run = await neverSaves("build", (turn) =>
      turn % 9 === 0 && turn < 40
        ? JSON.stringify({ series: [{ max: turn }] })
        : empty
    )
    expect(run.turns).toBe(46)
  })

  it("never stop a run whose reads keep finding data", async () => {
    for (const kind of ["investigate", "build"] as const) {
      const run = await neverSaves(kind, (turn) =>
        JSON.stringify({ series: [{ max: turn }] })
      )
      expect(run.reads).toBe(lastTurn)
    }
  })
})

describe("what counts as new", () => {
  const outcomes = (...contents: string[]) => {
    const results = noResults()
    return contents.map((content) => bringsNew(results, "query_range", content))
  }

  it("ignores the query and times that a result repeats", () => {
    expect(
      outcomes(
        '{"query":"a","from":"1","to":"2","series":[{"max":3}]}',
        '{"to":"9","query":"b","from":"8","series":[{"max":3}]}',
        '{"query":"a","from":"1","to":"2","series":[{"max":4}]}'
      )
    ).toEqual([true, false, true])
  })

  it("takes an empty answer as nothing and a zero as data", () => {
    expect(
      outcomes(
        '{"empty":true,"hint":"no metric x","series":[]}',
        '{"services":[],"truncated":false}',
        "[]",
        "",
        '{"values":[{"value":0}]}'
      )
    ).toEqual([false, false, false, false, true])
  })
})

describe("the count of fruitless turns", () => {
  const start = (investigating = false) =>
    Guard.create(
      {
        mode: investigating ? "investigate" : "create",
        agent: agentSettings.parse({ loop: investigating }),
        investigation: investigating,
        building: !investigating,
      },
      (name) => toolPhase(name, name.startsWith("query"))
    )
  const turn = (
    guard: Guard,
    name: string,
    input: string,
    isError = false,
    content = empty
  ) => {
    guard.beginTurn({ saves: 0 })
    const call = { name, input }
    guard.settle(call, guard.admit(call), {
      isError,
      content,
      settled: null,
    })
    return guard.endTurn()
  }
  const count = (guard: Guard) => guard.state.results?.fruitlessTurns

  it("counts failed reads, starts over on a write and on changed hypotheses", () => {
    const guard = start()
    turn(guard, "query_range", '{"query":"a"}', true)
    turn(guard, "query_range", '{"query":"b"}')
    expect(count(guard)).toBe(2)
    turn(guard, "set_dashboard_title", '{"title":"x"}')
    expect(count(guard)).toBe(0)
    turn(guard, "query_range", '{"query":"c"}')
    turn(
      guard,
      "note_hypotheses",
      '{"hypotheses":[{"id":"h1","text":"t","status":"open"}]}'
    )
    expect(count(guard)).toBe(0)
  })

  it("goes on after a restart, with the results it has seen", () => {
    const guard = start()
    turn(guard, "query_range", '{"query":"a"}', false, '{"max":3}')
    turn(guard, "query_range", '{"query":"b"}')
    guard.restart()
    turn(guard, "query_range", '{"query":"c"}', false, '{"max":3}')
    expect(count(guard)).toBe(2)
  })

  it("keeps its state small and without results or queries", () => {
    const guard = start()
    for (let i = 0; i < 2500; i++) {
      turn(
        guard,
        "query_range",
        `{"query":"secret${i}"}`,
        false,
        `{"max":${i}}`
      )
      guard.state.reads = {}
    }
    const stored = JSON.stringify(guard.state.results)
    expect(stored.length).toBeLessThan(50_000)
    expect(stored).not.toMatch(/secret|max|query/)
  })

  it("reminds a run every 10 turns that it has not saved, and refuses nothing", () => {
    const guard = start()
    const reminded = Array.from({ length: 35 }, (_, i) =>
      turn(guard, "query_range", `{"query":"${i}"}`, false, `{"max":${i}}`)
    ).flatMap((end, i) => (end.nudge.includes("without a save") ? [i + 1] : []))
    expect(reminded).toEqual([10, 20, 30])
  })

  it("lets the call to save a supported cause go before the reminder", () => {
    const guard = start(true)
    for (let i = 0; i < 9; i++) {
      turn(guard, "query_range", `{"query":"${i}"}`, false, `{"max":${i}}`)
    }
    guard.seedLedger([
      {
        id: "h1",
        text: "t",
        status: "supported",
        evidence: ["e"],
      },
    ])
    const end = turn(guard, "query_range", '{"query":"x"}', false, '{"max":99}')
    expect(guard.state.results?.unsavedReadTurns).toBe(10)
    expect(end.nudge).toContain("supported cause")
  })

  it("starts over when a run is continued, also from a state stored before the count", () => {
    const guard = start()
    turn(guard, "query_range", '{"query":"a"}')
    guard.continueRun()
    expect(count(guard)).toBe(0)
    delete guard.state.results
    turn(guard, "query_range", '{"query":"b"}')
    expect(count(guard)).toBe(1)
  })

  const valid = '{"ok":true,"diagnostics":[]}'
  const check = (guard: Guard, query: string) =>
    turn(guard, "lint_query", JSON.stringify({ query }), false, valid)

  it("never stops or nudges a run for checking different queries", () => {
    const guard = start()
    const ends = Array.from({ length: 12 }, (_, i) => check(guard, `q${i}`))
    expect(ends.filter((end) => end.stop !== undefined)).toEqual([])
    expect(ends.filter((end) => end.nudge.includes("nothing new"))).toEqual([])
    expect(count(guard)).toBe(0)
  })

  it("stays as it is over a check, and grows when the check is repeated", () => {
    const guard = start()
    for (let i = 0; i < 5; i++) {
      turn(guard, "query_range", `{"query":"${i}"}`)
    }
    expect(check(guard, "a").nudge).toBe("")
    expect(count(guard)).toBe(5)
    check(guard, "a")
    expect(count(guard)).toBe(6)
  })

  it("lets an investigation that ended for it read on when it is continued", () => {
    const ended = start(true)
    for (let i = 0; i < 12; i++) {
      turn(ended, "query_range", `{"query":"${i}"}`)
    }
    expect(ended.state.nothingNew).toBe(true)
    const guard = new Guard(ended.snapshot(), (name) => toolPhase(name, true))
    guard.continueRun()
    const ends = Array.from({ length: 9 }, (_, i) =>
      turn(guard, "query_range", `{"query":"next${i}"}`)
    )
    expect(ends.filter((end) => end.stop !== undefined)).toEqual([])
    expect(guard.state.turn.answered).toBe(1)
    expect(guard.state.concludeAsked).toBe(false)
  })
})
