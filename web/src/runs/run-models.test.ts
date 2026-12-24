import { describe, expect, it } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture, type Partially } from "@/test/api-fixtures"
import { dataPanel } from "@/test/panel-frames"

import {
  askAboutEvidence,
  evidenceDataPanel,
  evidenceRead,
  firstQueryText,
  ledgerRows,
  liveRunId,
  pickedFirst,
  railDiff,
  railDocks,
  railFigureId,
  railRun,
  railTableHeight,
  readCount,
  readMeta,
  shownSidebarWidth,
  slotPanel,
  sparklineSeries,
} from "./evidence-rail-model"
import {
  budgetOf,
  budgetStepText,
  durationText,
  evidenceLabel,
  evidenceSoFar,
  hypothesisLabel,
  isPartialAnswer,
  lastBudgetStep,
  leadingHypothesis,
  ledgerCountsText,
  queryResultText,
  runKindOf,
  runMetaText,
  runStateOf,
  stageMarks,
  stepTally,
  windowText,
} from "./run-record"

type Step = ReturnType<typeof componentSchemas.AgentStep.parse>
type Usage = ReturnType<typeof componentSchemas.AgentUsage.parse>

function step(patch: Partially<Step> = {}): Step {
  return fixture(componentSchemas.AgentStep, {
    status: "ok",
    duration_ms: 120,
    ...patch,
  })
}

function query(
  patch: Partial<NonNullable<Step["query"]>> = {}
): NonNullable<Step["query"]> {
  return {
    datasource_uid: "p",
    datasource_name: "Prom",
    text: "up",
    rows: 0,
    series: 2,
    points: 10,
    empty: false,
    ...patch,
  }
}

function usage(patch: Partially<Usage>): Usage {
  return fixture(componentSchemas.AgentUsage, patch)
}

const now = new Date("2026-12-01T12:00:00Z")

describe("run record", () => {
  it.each([
    [
      {
        kind: "investigate",
        intent: "ask",
        base_version: null,
        result_kind: "none",
      },
      "Investigate",
    ],
    [{ intent: "ask", base_version: 3, result_kind: "answer" }, "Ask"],
    [{ intent: "ask", base_version: null, result_kind: "none" }, "Ask"],
    [{ intent: "ask", base_version: 3, result_kind: "none" }, "Ask"],
    [
      {
        intent: "ask",
        base_version: null,
        result_kind: "none",
        build: {
          saves: 1,
          panels: 1,
          planned_panels: 3,
          title: "Checkout",
          updated_at: "2026-11-25T14:00:30Z",
        },
      },
      "Build",
    ],
    [{ intent: "apply", base_version: 3, result_kind: "proposal" }, "Revise"],
    [{ intent: "apply", base_version: 3, result_kind: "none" }, "Revise"],
    [
      {
        intent: "apply",
        base_version: 3,
        result_kind: "none",
        proposal_id: "p",
      },
      "Revise",
    ],
    [{ intent: "apply", base_version: null, result_kind: "none" }, "Build"],
    [{ intent: "apply", base_version: null, result_kind: "version" }, "Build"],
    [
      { intent: "apply", base_version: null, result_kind: "partial_version" },
      "Build",
    ],
    [{ intent: "apply", base_version: null, result_kind: "answer" }, "Ask"],
  ] as const)("names the kind of run %j", (request, kind) => {
    expect(runKindOf(request)).toBe(kind)
  })

  it("names a build whose dashboard exists a build, not a revision", () => {
    const request = fixture(componentSchemas.AgentRequest, {
      kind: "build",
      intent: "apply",
      base_version: null,
      dashboard_id: "7d3b1c2e-0000-4000-8000-000000000001",
      result_kind: "version",
      status: "succeeded",
      state: "succeeded",
    })
    const kind = runKindOf(request)
    expect(kind).toBe("Build")
    expect(runStateOf(request, kind)).toEqual({ word: "Saved", tone: "ok" })
  })

  it.each([
    [{ status: "running", state: "canceling" }, "Ask", "Stopping"],
    [{ status: "queued", state: "queued" }, "Ask", "Queued"],
    [
      { status: "running", state: "running", usage: { stage: "test" } },
      "Investigate",
      "Testing",
    ],
    [
      { status: "running", state: "running", usage: { stage: "test" } },
      "Ask",
      "Running",
    ],
    [{ status: "succeeded", state: "succeeded" }, "Revise", "Proposal ready"],
    [
      { status: "failed", state: "canceled", failure_code: "canceled" },
      "Ask",
      "Stopped",
    ],
    [
      { status: "failed", state: "failed", failure_code: "call_ceiling" },
      "Ask",
      "Stopped at the ceiling",
    ],
    [
      { status: "failed", state: "failed", failure_code: "budget_exhausted" },
      "Ask",
      "Stopped at the limit",
    ],
    [
      { status: "failed", state: "failed", failure_code: "daily_spend_limit" },
      "Ask",
      "Not started",
    ],
    [
      { status: "failed", state: "failed", failure_code: "daily_run_limit" },
      "Ask",
      "Not started",
    ],
    [
      { status: "failed", state: "failed", failure_code: null },
      "Ask",
      "Run failed",
    ],
  ] as const)("words a run %j of kind %s", (request, kind, word) => {
    expect(runStateOf({ failure_code: null, ...request }, kind).word).toBe(word)
  })

  it("names the agent a run waits for", () => {
    const waiting = {
      status: "queued",
      state: "queued",
      failure_code: null,
      waits_until: "2026-01-02T00:00:00Z",
    } as const
    const pager = { kind: "a2a", id: "a1", name: "Pager bot" } as const
    expect(runStateOf({ ...waiting, assigned_to: pager }, "Ask").word).toBe(
      "Waiting for Pager bot"
    )
    expect(runStateOf(waiting, "Ask").word).toBe("Waiting for its agent")
  })

  it("calls an answer partial only when a source could not be read", () => {
    const partial = {
      not_checked: [
        {
          name: "Loki",
          datasource: null,
          reason: "timed_out" as const,
          note: null,
        },
      ],
    }
    expect(
      runStateOf(
        { status: "succeeded", state: "succeeded", failure_code: null },
        "Ask",
        partial
      )
    ).toEqual({ word: "Partial answer", tone: "warning" })
    expect(
      isPartialAnswer({
        not_checked: [
          { name: "x", datasource: null, reason: "no_match", note: null },
        ],
      })
    ).toBe(false)
    expect(isPartialAnswer(null)).toBe(false)
  })

  it.each([
    [undefined, false, ["current", "todo", "todo", "todo"]],
    [undefined, true, ["todo", "todo", "todo", "todo"]],
    ["test", false, ["done", "done", "current", "todo"]],
    ["conclude", true, ["done", "done", "done", "done"]],
  ] as const)(
    "marks the stages at %s (finished %s)",
    (stage, finished, marks) => {
      expect(stageMarks(stage, finished)).toEqual(marks)
    }
  )

  it("words the call budget", () => {
    expect(budgetOf(null)).toBeNull()
    expect(budgetOf(usage({}))).toBeNull()
    expect(budgetOf(usage({ calls_used: 3, call_limit: 10 }))).toEqual({
      used: 3,
      limit: 10,
      ceiling: null,
      calls: "3 of 10 calls",
      text: "3 of 10 calls",
    })
    expect(
      budgetOf(usage({ calls_used: 3, call_limit: 10, call_ceiling: 40 }))?.text
    ).toBe("3 of 10 calls, ceiling 40")
    expect(budgetStepText({ from: 10, to: 20, ceiling: 40 })).toBe(
      "Budget raised from 10 to 20 calls. It stops at the ceiling of 40."
    )
    expect(
      budgetStepText({
        from: 10,
        to: 20,
        ceiling: 40,
        hypotheses: ["h1", "h2"],
      })
    ).toBe(
      "Budget raised from 10 to 20 calls after H1 and H2 moved forward. It stops at the ceiling of 40."
    )
    expect(
      lastBudgetStep([
        step({ budget: { from: 1, to: 2, ceiling: 3 } }),
        step({ budget: { from: 2, to: 3, ceiling: 3 } }),
        step(),
      ])
    ).toEqual({ from: 2, to: 3, ceiling: 3 })
    expect(lastBudgetStep([step()])).toBeNull()
  })

  it.each([
    [
      {
        from: "2026-12-01T09:00:00Z",
        to: "2026-12-01T10:00:00Z",
        as_of: null,
        scope: { time_zone: "UTC" },
      },
      "09:00 to 10:00",
    ],
    [
      {
        from: "2026-12-01T09:00:00Z",
        to: "2026-12-01T10:00:00Z",
        as_of: null,
        scope: { time_zone: "Asia/Kolkata" },
      },
      "14:30 to 15:30 GMT+5:30",
    ],
    [
      {
        from: "2026-11-30T09:00:00Z",
        to: "2026-11-30T10:00:00Z",
        as_of: null,
        scope: { time_zone: "UTC" },
      },
      "30 Nov 09:00 to 10:00",
    ],
    [
      {
        from: "2025-11-30T23:00:00Z",
        to: "2025-12-01T01:00:00Z",
        as_of: null,
        scope: { time_zone: "UTC" },
      },
      "30 Nov 2025 23:00 to 1 Dec 2025 01:00",
    ],
    [
      {
        from: null,
        to: null,
        as_of: "2026-11-14T09:00:00Z",
        scope: { time_zone: "Nowhere/Else" },
      },
      expect.stringMatching(/^as of 14 Nov \d\d:00$/),
    ],
    [{ from: null, to: null, as_of: "soon", scope: null }, null],
    [{ from: null, to: "now", as_of: null }, null],
    [{ from: "x", to: "y", as_of: null }, null],
  ])("words the run window %j", (request, text) => {
    expect(windowText(request, now)).toEqual(text)
  })

  it.each([
    [{ steps: 0, running: false }, "0 steps"],
    [
      {
        steps: 1,
        running: false,
        took: "4s",
        cost: "$0.01",
        window: "09:00 to 10:00",
      },
      "1 step · 4s · $0.01 · 09:00 to 10:00",
    ],
    [{ steps: 2, running: true, cost: "$0.01" }, "step 3 · $0.01 so far"],
    [{ steps: null, running: false, took: "4s" }, "4s"],
  ])("summarises run meta %j", (parts, text) => {
    expect(runMetaText(parts)).toBe(text)
  })

  it("tallies steps", () => {
    const steps = [
      step(),
      step({ status: "error" }),
      step({ query: query({ empty: true }) }),
      step({ query: query() }),
    ]
    expect(stepTally(steps, true, "H2")).toEqual({
      ticks: ["done", "failed", "empty", "done", "current"],
      text: "3 done · 1 failed · testing H2 · 1 returned no rows",
    })
    expect(stepTally([step()], true, null).text).toBe("1 done · 1 running")
    expect(stepTally([step()], false, null)).toEqual({
      ticks: ["done"],
      text: "1 done",
    })
    expect(evidenceSoFar(steps)).toBe(1)
  })

  it("names hypotheses and the leading one", () => {
    const hypotheses = [
      { id: "h1", text: "DNS", status: "ruled_out" as const },
      { id: "h2", text: "Deploy", status: "supported" as const },
      { id: "h3", text: "Cache", status: "open" as const },
      { id: "h4", text: "Disk", status: "open" as const },
    ]
    expect(hypothesisLabel(hypotheses, "h3")).toBe("H3")
    expect(hypothesisLabel(hypotheses, undefined)).toBeNull()
    expect(leadingHypothesis(usage({ hypotheses, focus: "h4" }))).toEqual({
      label: "H4",
      text: "Disk",
    })
    expect(leadingHypothesis(usage({ hypotheses }))).toEqual({
      label: "H2",
      text: "Deploy",
    })
    expect(
      leadingHypothesis(
        usage({
          hypotheses: [hypotheses[2]].filter((item) => item !== undefined),
        })
      )
    ).toEqual({ label: "H1", text: "Cache" })
    expect(leadingHypothesis(null)).toBeNull()
    expect(ledgerCountsText(usage({ hypotheses, focus: "h3" }), false)).toEqual(
      ["1 testing", "1 supported", "1 open", "1 ruled out"]
    )
    expect(ledgerCountsText(usage({ hypotheses }), true)).toEqual([
      "1 confirmed",
      "2 open",
      "1 ruled out",
    ])
  })

  it.each([
    [{ rows: 0, series: 0, points: 0, empty: true }, "no data"],
    [{ rows: 1, series: 0, points: 0, empty: false }, "1 row"],
    [{ rows: 7, series: 0, points: 0, empty: false }, "7 rows"],
    [{ rows: 0, series: 2, points: 1, empty: false }, "2 series, 1 point"],
    [{ rows: 0, series: 0, points: 5, empty: false }, "5 points"],
  ])("words a query result %j", (result, text) => {
    expect(queryResultText(result)).toBe(text)
  })

  it("words durations and evidence labels", () => {
    expect([durationText(20), durationText(1234)]).toEqual(["<0.1s", "1.2s"])
    expect([evidenceLabel("evidence-4"), evidenceLabel("custom")]).toEqual([
      "E4",
      "custom",
    ])
  })
})

describe("evidence rail", () => {
  it("docks beside the chat column only when it fits", () => {
    expect(
      shownSidebarWidth({ width: 240, collapsed: false, folded: false })
    ).toBe(240)
    expect(
      shownSidebarWidth({ width: 240, collapsed: true, folded: false })
    ).toBeLessThan(240)
    expect(railDocks(2400, 240)).toBe(true)
    expect(railDocks(1000, 240)).toBe(false)
  })

  it("picks the run, diff and item to show", () => {
    const runs = [
      { id: "a", evidence: 2 },
      { id: "b", evidence: 0 },
      { id: "c", evidence: 1 },
    ]
    expect(railRun(runs, "a")?.id).toBe("a")
    expect(railRun(runs, "b")?.id).toBe("c")
    expect(railRun([], null)).toBeNull()
    const diffs = [{ requestId: "a" }, { requestId: "b" }]
    expect(railDiff(diffs, "b", "a")).toEqual({ requestId: "b" })
    expect(railDiff(diffs, null, "a")).toEqual({ requestId: "a" })
    expect(railDiff(diffs, null, null)).toEqual({ requestId: "b" })
    expect(railDiff([], null, null)).toBeNull()
    const items = [{ id: "x" }, { id: "y" }]
    expect(pickedFirst(items, "y").map((item) => item.id)).toEqual(["y", "x"])
    expect(pickedFirst(items, "z")).toBe(items)
    expect(railFigureId("r1", "evidence-1")).toBe("rail-run-r1-evidence-1")
  })

  it("asks about a piece of evidence with its query and window", () => {
    const panel = dataPanel("timeseries", {
      queries: [{ query: "hidden", hide: true }, { query: " rate(x[5m]) " }],
    })
    expect(firstQueryText(panel)).toBe(" rate(x[5m]) ")
    expect(
      firstQueryText(dataPanel("timeseries", { queries: [{ query: "  " }] }))
    ).toBeNull()
    expect(
      firstQueryText({
        id: "t",
        type: "text",
        title: "",
        content: "",
        gridPos: { x: 0, y: 0, w: 1, h: 1 },
      })
    ).toBeNull()
    const item = { label: "E1", title: "Errors", from: "a", to: "b" }
    expect(askAboutEvidence(item, "up", " why? ")).toBe(
      'About evidence E1 "Errors" of your answer above (a to b, query: up):\nwhy?'
    )
    expect(askAboutEvidence(item, null, "why?")).toBe(
      'About evidence E1 "Errors" of your answer above (a to b):\nwhy?'
    )
    expect(askAboutEvidence(item, "x".repeat(1200), "q")).toContain(
      `query: ${"x".repeat(999)}…)`
    )
  })

  it("finds an evidence panel and places it in a slot", () => {
    const panels = [
      dataPanel("timeseries", { id: "evidence-1" }),
      {
        id: "evidence-2",
        type: "text" as const,
        title: "",
        content: "",
        gridPos: { x: 0, y: 0, w: 1, h: 1 },
      },
    ]
    const found = evidenceDataPanel(panels, "evidence-1")
    expect(found?.id).toBe("evidence-1")
    expect(evidenceDataPanel(panels, "evidence-2")).toBeNull()
    expect(
      found === null ? null : slotPanel(found, { id: "s", y: 4, title: "E1" })
    ).toMatchObject({
      id: "s",
      title: "E1",
      gridPos: { x: 0, y: 4, w: 24, h: 8 },
    })
  })

  it("describes the read behind a piece of evidence", () => {
    const steps = [
      step({ query: query({ evidence_id: "evidence-1", rows: 2 }) }),
      step({
        query: query({ evidence_id: "evidence-1", rows: 40, series: 0 }),
      }),
      step({ status: "error", query: query({ evidence_id: "evidence-1" }) }),
      step(),
    ]
    expect(evidenceRead(steps, "evidence-1")?.query?.rows).toBe(40)
    expect(evidenceRead(steps, "evidence-9")).toBeNull()
    expect(readCount(steps)).toBe(3)
    expect(readMeta(step(), false, false)).toEqual({
      text: "0.1s",
      hiddenRows: null,
    })
    expect(readMeta(step({ query: query({ rows: 40 }) }), true, false)).toEqual(
      { text: "5 of 40 rows · 0.1s", hiddenRows: 40 }
    )
    expect(readMeta(step({ query: query({ rows: 40 }) }), true, true)).toEqual({
      text: "40 rows · 0.1s",
      hiddenRows: null,
    })
    const sizes = { chrome: 10, header: 20, row: 5 }
    expect([
      railTableHeight(0, false, sizes),
      railTableHeight(40, false, sizes),
      railTableHeight(40, true, sizes),
    ]).toEqual([35, 55, 155])
  })

  it("draws a sparkline from the first frame with two points", () => {
    expect(
      sparklineSeries([
        { fields: [{ type: "string", values: ["a"] }] },
        {
          fields: [
            { type: "time", values: [1] },
            { type: "number", values: [2] },
          ],
        },
        {
          fields: [
            { type: "time", values: [1, 2, "x"] },
            { type: "number", values: [5, 6, 7] },
          ],
        },
      ])
    ).toEqual([
      [1, 5],
      [2, 6],
    ])
    expect(sparklineSeries([])).toEqual([])
  })

  it("lists live hypotheses, falling back to the saved ones", () => {
    const saved = [
      {
        text: "deploy",
        status: "confirmed" as const,
        evidence: ["evidence-1"],
        detail: "rollout at 9",
      },
      { text: "DNS", status: "ruled_out" as const, evidence: [], detail: null },
    ]
    expect(
      ledgerRows(
        {
          focus: "h1",
          hypotheses: [
            {
              id: "h1",
              text: "Deploy",
              status: "open",
              next: "read the rollout",
              evidence: ["line"],
            },
            { id: "h2", text: "Cache", status: "open" },
            { id: "h3", text: "DNS", status: "ruled_out" },
            { id: "h4", text: "Disk", status: "supported", next: "x" },
          ],
        },
        saved,
        true
      ).map((row) => [
        row.label,
        row.word,
        row.struck,
        row.next,
        row.lines,
        row.evidence,
      ])
    ).toEqual([
      ["H1", "Testing", false, "read the rollout", ["line"], ["evidence-1"]],
      ["H2", "Open", false, null, [], []],
      ["H3", "Ruled out", true, null, [], []],
      ["H4", "Confirmed", false, null, [], []],
    ])
    expect(
      ledgerRows(
        { hypotheses: [{ id: "h", text: "x", status: "supported" }] },
        [],
        false
      )[0]?.word
    ).toBe("Supported")
    expect(
      ledgerRows(null, saved, true).map((row) => [row.key, row.word, row.lines])
    ).toEqual([
      ["saved-0", "Confirmed", ["rollout at 9"]],
      ["saved-1", "Ruled out", []],
    ])
  })

  it.each([
    [[], null],
    [
      [
        {
          id: "a",
          summary: { status: "running", kind: "investigate", redacted: false },
        },
      ],
      "a",
    ],
    [
      [
        {
          id: "a",
          summary: { status: "queued", intent: "ask", redacted: false },
        },
      ],
      "a",
    ],
    [
      [
        {
          id: "a",
          summary: { status: "running", intent: "ask", redacted: true },
        },
      ],
      null,
    ],
    [
      [
        {
          id: "a",
          summary: {
            status: "succeeded",
            kind: "investigate",
            redacted: false,
          },
        },
      ],
      null,
    ],
    [
      [
        {
          id: "a",
          summary: {
            status: "running",
            kind: "build",
            intent: "apply",
            redacted: false,
          },
        },
      ],
      null,
    ],
  ] as const)("finds the live run in %j", (turns, id) => {
    expect(liveRunId(turns)).toBe(id)
  })
})
