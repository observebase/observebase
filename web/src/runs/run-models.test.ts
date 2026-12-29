import { describe, expect, it } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture } from "@/test/api-fixtures"
import { dataPanel } from "@/test/panel-frames"

import {
  evidenceDataPanel,
  ledgerRows,
  liveRunId,
  slotPanel,
} from "./evidence-model"
import {
  isPartialAnswer,
  queryResultText,
  runKindOf,
  runMetaText,
  runStateOf,
  stageMarks,
  windowText,
} from "./run-record"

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
      { status: "failed", state: "failed", failure_code: "nothing_new" },
      "Ask",
      "Stopped, nothing new",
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

  it.each([
    [{ rows: 0, series: 0, points: 0, empty: true }, "no data"],
    [{ rows: 1, series: 0, points: 0, empty: false }, "1 row"],
    [{ rows: 7, series: 0, points: 0, empty: false }, "7 rows"],
    [{ rows: 0, series: 2, points: 1, empty: false }, "2 series, 1 point"],
    [{ rows: 0, series: 0, points: 5, empty: false }, "5 points"],
  ])("words a query result %j", (result, text) => {
    expect(queryResultText(result)).toBe(text)
  })
})

describe("evidence rail", () => {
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
