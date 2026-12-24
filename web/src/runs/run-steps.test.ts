import { describe, expect, it } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture, type Partially } from "@/test/api-fixtures"

import { editedRunPlan } from "./edit-request-model"
import {
  sheetDismisses,
  sheetDrag,
  sheetDragStarts,
} from "./evidence-sheet-model"
import {
  brushAnnotation,
  investigation,
  momentAnnotation,
} from "./lead-chart-model"
import { addedTarget } from "./pin-capture"
import {
  latestPin,
  leadEvidence,
  pinDay,
  pinnedEntries,
  pinnedLabel,
  pinsOf,
} from "./pin-model"
import { useRailStore } from "./rail-store"
import { stepExploreKind, stepExploreTarget } from "./step-explore"
import {
  narrowerWindow,
  sameWindow,
  stepProblem,
  stepTitle,
  widerWindow,
} from "./step-model"

type Step = ReturnType<typeof componentSchemas.AgentStep.parse>
type Pin = ReturnType<typeof componentSchemas.EvidencePin.parse>

function step(patch: Partially<Step>): Step {
  return fixture(componentSchemas.AgentStep, {
    status: "ok",
    phase: "query",
    message: "",
    duration_ms: 2400,
    ...patch,
  })
}

const read = {
  datasource_uid: "p",
  datasource_name: "Prom",
  text: "up",
  rows: 0,
  series: 1,
  points: 2,
  empty: false,
}

describe("steps", () => {
  it.each([
    [
      { tool: "query_range", query: read },
      "prometheus",
      "Errors",
      { action: "query Prometheus", label: "Errors" },
    ],
    [
      { tool: "query_instant", query: read },
      "loki",
      null,
      { action: "search Loki", label: null },
    ],
    [
      { tool: "query_range", query: read },
      "graphite",
      null,
      { action: "query", label: null },
    ],
    [
      { tool: "measure_window", query: read },
      "prometheus",
      null,
      { action: "measure", label: null },
    ],
    [
      { tool: "measure_aggregate" },
      undefined,
      null,
      { action: "aggregate", label: null },
    ],
    [
      { tool: "list_label_values" },
      undefined,
      "x",
      { action: "list label values", label: "x" },
    ],
    [
      { tool: "record_hypothesis", phase: "ledger", message: " H1 opened " },
      undefined,
      "x",
      { action: "record hypothesis", label: "H1 opened" },
    ],
    [
      { tool: "set_stage", phase: "stage", message: "  " },
      undefined,
      null,
      { action: "set stage", label: null },
    ],
  ] as const)("titles step %j on %s", (patch, type, evidence, title) => {
    expect(stepTitle(step(patch), type, evidence)).toEqual(title)
  })

  const unreachable = {
    name: "Loki",
    datasource: "l",
    datasource_name: "Main Loki",
    reason: "unreachable" as const,
    note: null,
  }
  const denied = {
    name: "Audit",
    datasource: "a",
    reason: "no_access" as const,
    note: null,
  }

  it.each([
    [{}, [], null],
    [
      { query: { ...read, empty: true } },
      [],
      {
        tone: "empty",
        text: "Nothing matched in this window. That is a result, not an error.",
        action: { kind: "widen" },
      },
    ],
    [
      { status: "error", code: "datasource_unavailable" },
      [unreachable],
      {
        tone: "unreachable",
        text: "Main Loki is unreachable, so this answer leaves it out.",
        action: { kind: "retry", label: "Retry with Main Loki" },
      },
    ],
    [
      { status: "error", code: "datasource_unavailable" },
      [],
      {
        tone: "unreachable",
        text: "The datasource is unreachable, so this answer leaves it out.",
        action: { kind: "retry", label: "Try again" },
      },
    ],
    [
      { status: "error", code: "query_timeout", duration_ms: 300 },
      [],
      {
        tone: "timeout",
        text: "Timed out after 1 s.",
        action: { kind: "narrow" },
      },
    ],
    [
      { status: "error", code: "admins_only_datasource" },
      [denied],
      {
        tone: "no-access",
        text: "You cannot read Audit (Admins only). Answered without it.",
        action: null,
      },
    ],
    [
      { status: "error", code: "admins_only_datasource" },
      [],
      {
        tone: "no-access",
        text: "You cannot read this datasource (Admins only). Answered without it.",
        action: null,
      },
    ],
    [
      { status: "error", code: "unknown_datasource" },
      [denied],
      {
        tone: "no-access",
        text: "You cannot read Audit (Admins only). Answered without it.",
        action: null,
      },
    ],
    [
      {
        status: "error",
        code: "unknown_datasource",
        message: " no such source ",
      },
      [],
      { tone: "failed", text: "no such source", action: null },
    ],
    [
      { status: "error", code: "out_of_scope_datasource" },
      [],
      {
        tone: "failed",
        text: expect.stringMatching(
          /^This datasource is outside the scope/
        ) as string,
        action: null,
      },
    ],
    [
      { status: "error" },
      [],
      { tone: "failed", text: "This step failed.", action: null },
    ],
  ] as const)("explains step problem %j", (patch, notChecked, problem) => {
    expect(stepProblem(step(patch), notChecked)).toEqual(problem)
  })

  const hour = { from: "2026-12-01T10:00:00Z", to: "2026-12-01T11:00:00Z" }
  const end = String(Date.parse(hour.to))

  it("offers the same, a narrower and a wider window", () => {
    expect(
      sameWindow({ ...hour, scope: { from: "now-1h", to: "now" } })
    ).toEqual({ label: "", from: "now-1h", to: "now" })
    expect(sameWindow(hour)).toEqual({
      label: "",
      from: String(Date.parse(hour.from)),
      to: end,
    })
    expect(sameWindow({ from: null, to: null })).toBeNull()
    expect(narrowerWindow(hour)).toEqual({
      label: "15m",
      from: String(Date.parse(hour.to) - 900_000),
      to: end,
    })
    expect(
      widerWindow({ ...hour, scope: { from: "now-1h", to: "now" } })
    ).toEqual({ label: "6h", from: "now-6h", to: "now" })
    expect(
      narrowerWindow({ from: "2026-12-01T10:55:00Z", to: hour.to })
    ).toBeNull()
    expect(
      widerWindow({ from: "2026-11-01T00:00:00Z", to: hour.to })
    ).toBeNull()
    expect(widerWindow({ from: hour.to, to: hour.from })).toBeNull()
  })

  it.each([
    ["prometheus", "metrics"],
    ["loki", "logs"],
    ["jaeger", "traces"],
    ["graphite", null],
  ])("explores a %s step as %s", (type, kind) => {
    expect(stepExploreKind(type)).toBe(kind)
  })

  it("links a step's read to its explore page", () => {
    const range = { from: "1", to: "2" }
    expect(
      stepExploreTarget(read, "query_instant", "prometheus", range)
    ).toMatchObject({
      params: { datasourceUid: "p" },
      search: { q: "up", from: "1", to: "2", mode: "table" },
    })
    expect(
      stepExploreTarget({ ...read, text: '{app="a"}' }, "query_range", "loki", {
        from: null,
        to: null,
      })?.search
    ).toEqual({ q: '{app="a"}' })
    expect(
      stepExploreTarget(
        { ...read, text: "rate($metric[5m])" },
        "query_range",
        "prometheus",
        range
      )
    ).toBeNull()
    expect(
      stepExploreTarget(
        { ...read, text: " " },
        "query_range",
        "prometheus",
        range
      )
    ).toBeNull()
    expect(stepExploreTarget(read, "query_range", undefined, range)).toBeNull()
    expect(stepExploreTarget(read, "query_range", "graphite", range)).toBeNull()
  })
})

describe("pins and the lead chart", () => {
  function pin(patch: Partially<Pin>): Pin {
    return fixture(componentSchemas.EvidencePin, patch)
  }
  const items = [
    {
      id: "evidence-1",
      label: "E1",
      title: "Errors",
      from: "",
      to: "",
      own: false,
    },
    {
      id: "evidence-2",
      label: "E2",
      title: "Latency",
      from: "",
      to: "",
      own: false,
    },
  ]

  it("finds a run's pins and labels them", () => {
    const pins = [
      pin({ id: "a", request_id: "r1", evidence_id: "evidence-1" }),
      pin({ id: "b", request_id: "r1", evidence_id: "evidence-2" }),
      pin({ id: "c", request_id: "r2", evidence_id: "evidence-1" }),
    ]
    expect(pinsOf(pins, "r1").map((item) => item.id)).toEqual(["a", "b"])
    expect(pinsOf(pins, "r1", "evidence-2").map((item) => item.id)).toEqual([
      "b",
    ])
    expect(latestPin(pins, "r1")?.id).toBe("b")
    expect(latestPin(pins, "r9")).toBeNull()
    expect(pinnedLabel(pins[1] ?? pin({}), items)).toBe("E2")
    expect(pinnedLabel(pin({ evidence_id: "evidence-7" }), items)).toBe(
      "Evidence"
    )
    expect(
      pinnedEntries(pins, (id) => (id === "r1" ? items : undefined)).map(
        (entry) => [entry.pin.id, entry.item?.label ?? null]
      )
    ).toEqual([
      ["c", null],
      ["b", "E2"],
      ["a", "E1"],
    ])
  })

  it("dates pins and picks the lead evidence", () => {
    const now = new Date("2026-12-01T12:00:00Z")
    expect(pinDay("2026-11-03T10:00:00Z", now, "UTC")).toBe("3 Nov")
    expect(pinDay("2025-11-03T10:00:00Z", now, "UTC")).toBe("3 Nov 2025")
    expect(pinDay("2026-11-03T10:00:00Z", now)).toMatch(/Nov/)
    const cited = fixture(componentSchemas.FindingCause, {
      evidence: {
        panels: ["evidence-2"],
        facts: [],
        trace_ids: [],
        queries: [],
      },
    })
    expect(leadEvidence({ causes: [] }, items.slice(0, 1))?.id).toBe(
      "evidence-1"
    )
    expect(leadEvidence({ causes: [cited] }, items)?.id).toBe("evidence-2")
    expect(leadEvidence({ causes: [] }, items)).toBeNull()
  })

  it("draws the moment, the brush and the investigation it starts", () => {
    const moment = {
      at: "2026-12-01T09:00:00Z",
      clock: "09:00",
      trigger: "deploy api v2",
      label: "deploy api v2 at 09:00",
    }
    const actor = fixture(componentSchemas.Finding, {}).actor
    expect(
      momentAnnotation(moment, { id: "f1", actor, created_at: "c" })
    ).toMatchObject({
      id: "moment-f1",
      time_from: moment.at,
      time_to: null,
      text: moment.label,
      created_at: "c",
    })
    expect(brushAnnotation({ from: "1", to: "2" })).toMatchObject({
      id: "selected-range",
      time_from: "1",
      time_to: "2",
      text: "Your selection",
      actor: null,
    })
    const window = { from: "2026-12-01T08:00:00Z", to: "2026-12-01T10:00:00Z" }
    expect(investigation(moment, window, "UTC")).toEqual({
      prompt: "Investigate what started at 09:00 UTC, around deploy api v2.",
      window: {
        from: String(Date.parse(window.from)),
        to: String(Date.parse(window.to)),
      },
    })
    expect(
      investigation({ ...moment, trigger: null }, window, "UTC").prompt
    ).toBe("Investigate what started at 09:00 UTC.")
  })

  it("recognises the panel write an add panel made", () => {
    expect(
      addedTarget({
        key: ["dashboards", "d1", "saves"],
        variables: {},
        data: { kind: "saved", version: 7 },
      })
    ).toEqual({ kind: "dashboard", dashboardId: "d1", version: 7 })
    expect(
      addedTarget({
        key: ["dashboards", "d1", "saves"],
        variables: {},
        data: { kind: "conflict" },
      })
    ).toBeNull()
    expect(
      addedTarget({
        key: undefined,
        variables: { observationId: "o1", kind: "panel" },
        data: { block: { id: "b1" } },
      })
    ).toEqual({ kind: "observation", observationId: "o1", blockId: "b1" })
    expect(
      addedTarget({
        key: ["other"],
        variables: { observationId: "o1", kind: "note" },
        data: { block: { id: "b1" } },
      })
    ).toBeNull()
  })
})

describe("evidence sheet and rail", () => {
  it.each([
    [100, 90, 0, false],
    [100, 105, 5, false],
    [100, 120, 20, true],
  ])("drags from %i to %i", (start, y, distance, starts) => {
    expect(sheetDrag(start, y)).toBe(distance)
    expect(sheetDragStarts(distance)).toBe(starts)
  })

  it.each([
    [96, 800, true],
    [95, 800, false],
    [50, 200, true],
    [49, 200, false],
  ])("dismisses after %i of %i", (distance, height, dismissed) => {
    expect(sheetDismisses(distance, height)).toBe(dismissed)
  })

  it("remembers the rail's tab, pick and holds", () => {
    const rail = useRailStore.getState()
    rail.pick("r1", null)
    expect(useRailStore.getState()).toMatchObject({
      picked: { runId: "r1", evidenceId: null },
      tab: null,
    })
    rail.pick("r1", "evidence-1")
    expect(useRailStore.getState().tab).toBe("evidence")
    rail.setTab("ledger")
    rail.openTab("diff")
    expect(useRailStore.getState()).toMatchObject({
      tab: "diff",
      closed: false,
      summoned: true,
    })
    rail.openTab("pinned", "r2")
    expect(useRailStore.getState().picked).toEqual({
      runId: "r2",
      evidenceId: null,
    })
    rail.setClosed(true)
    expect(useRailStore.getState()).toMatchObject({
      closed: true,
      summoned: false,
    })
    rail.show("r3", "evidence-2")
    expect(useRailStore.getState()).toMatchObject({
      closed: false,
      summoned: true,
      tab: "evidence",
      picked: { runId: "r3", evidenceId: "evidence-2" },
    })
    rail.dismiss()
    rail.setClosed(false)
    rail.hold()
    rail.release()
    rail.release()
    expect(useRailStore.getState()).toMatchObject({
      summoned: false,
      closed: false,
      holds: 0,
    })
  })
})

describe("editing a request", () => {
  it.each([
    [
      { kind: "Revise", dashboardId: "d1" },
      "  move it  ",
      {
        via: "chat.turn",
        input: {
          kind: "revise",
          prompt: "move it",
          dashboardId: "d1",
          chatId: "c1",
          clientId: "k",
        },
        opens: "same",
      },
    ],
    [
      { kind: "Ask", dashboardId: null },
      " ",
      { error: "Write the request first." },
    ],
  ] as const)("plans a %j edit", (run, prompt, plan) => {
    expect(editedRunPlan(run, prompt, "c1", null, "k")).toEqual(plan)
  })

  it("sends an investigation edit as an investigate command", () => {
    const plan = editedRunPlan(
      { kind: "Investigate", dashboardId: null },
      "why?",
      "c1",
      null,
      "k"
    )
    expect(JSON.stringify(plan)).toContain("investigate")
    expect(plan).not.toHaveProperty("error")
  })
})
