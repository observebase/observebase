import { describe, expect, it } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture, type Partially } from "@/test/api-fixtures"

import {
  awaitsRecheck,
  canRepair,
  currentProblems,
  dashboardProblems,
  failingQueryCount,
  groupProblems,
  healthCellText,
  isHealthy,
  isProblemFilter,
  lastRunProblem,
  panelProblems,
  pollHealth,
  problemSubject,
  problemText,
  repairAction,
  repairLabel,
  repairOutcomeText,
  repairStatus,
  sortProblems,
  subjectSummary,
  summaryLabels,
  worstTone,
  type HealthItem,
  type HealthJob,
  type HealthProblem,
} from "./health-labels"
import { must } from "@/panels/must"

function problem(patch: Partial<HealthProblem>): HealthProblem {
  return {
    kind: "query_failed",
    panel_id: null,
    panel_title: null,
    variable: null,
    code: null,
    message: null,
    ...patch,
  }
}

function item(patch: Partially<HealthItem> = {}): HealthItem {
  return fixture(componentSchemas.HealthItem, {
    id: "d1",
    title: "API",
    can_edit: true,
    state: "failing",
    checked_version: 3,
    checked_at: "2026-12-01T10:00:00Z",
    skipped: null,
    repair: null,
    ...patch,
  })
}

const failing = problem({
  panel_id: "p1",
  panel_title: "Latency",
  message: "bad query",
})
const empty = problem({
  kind: "no_data",
  panel_id: "p2",
  panel_title: "Errors",
})
const unopened = problem({ kind: "unopened" })
const duplicate = problem({ kind: "duplicate_title" })

function job(patch: Partial<HealthJob> = {}): HealthJob {
  return {
    last_started_at: "s1",
    last_finished_at: null,
    last_outcome: null,
    running: false,
    ...patch,
  }
}

describe("problem filters", () => {
  it.each(["any", "imported", "no_data", "unopened"])("accepts %s", (value) => {
    expect(isProblemFilter(value)).toBe(true)
  })

  it.each(["", "everything", 3, undefined])("rejects %j", (value) => {
    expect(isProblemFilter(value)).toBe(false)
  })
})

describe("problem subjects and order", () => {
  it.each([
    [problem({ variable: "job", panel_title: "x" }), "Variable job"],
    [problem({ panel_title: "Latency", panel_id: "p1" }), "Latency"],
    [problem({ panel_id: "p9" }), "Panel p9"],
    [problem({}), ""],
  ])("names %j as %j", (value, subject) => {
    expect(problemSubject(value)).toBe(subject)
  })

  it("sorts by severity then subject", () => {
    const later = problem({ panel_title: "Zeta" })
    expect(sortProblems([unopened, empty, later, failing])).toEqual([
      failing,
      later,
      empty,
      unopened,
    ])
  })

  it("takes the worst tone", () => {
    expect(worstTone([unopened, empty])).toBe("warning")
    expect(worstTone([empty, failing])).toBe("critical")
    expect(worstTone([])).toBe("none")
  })
})

describe("current problems", () => {
  it("drops checked kinds while a recheck is pending", () => {
    const outdated = item({
      state: "outdated",
      problems: [failing, duplicate, unopened],
    })
    expect(awaitsRecheck(outdated)).toBe(true)
    expect(currentProblems(outdated)).toEqual([duplicate, unopened])
    expect(dashboardProblems(outdated)).toEqual([duplicate])
    expect(currentProblems(item({ problems: [failing] }))).toEqual([failing])
  })

  it("counts failing queries and variables, not other problems or ones awaiting a recheck", () => {
    const variable = problem({ kind: "variable_failed", variable: "env" })
    expect(
      failingQueryCount(
        item({ problems: [failing, variable, empty, duplicate, unopened] })
      )
    ).toBe(2)
    expect(
      failingQueryCount(item({ state: "outdated", problems: [failing] }))
    ).toBe(0)
    expect(failingQueryCount(item({ problems: [empty] }))).toBe(0)
  })

  it("maps problems to panels only for the drawn version", () => {
    const value = item({
      problems: [
        failing,
        empty,
        unopened,
        problem({ panel_id: "p1", kind: "no_data" }),
      ],
    })
    const byPanel = panelProblems(value, 3)
    expect([...byPanel.keys()]).toEqual(["p1", "p2"])
    expect(byPanel.get("p1")).toHaveLength(2)
    expect(panelProblems(value, 4).size).toBe(0)
  })
})

describe("groups", () => {
  it("groups by kind and message with their subjects", () => {
    const second = problem({ panel_title: "Traffic", message: "bad query" })
    const groups = groupProblems([second, failing, empty, unopened])
    expect(groups).toEqual([
      {
        kind: "query_failed",
        message: "bad query",
        subjects: ["Latency", "Traffic"],
      },
      { kind: "no_data", message: null, subjects: ["Errors"] },
      { kind: "unopened", message: null, subjects: [] },
    ])
    expect(subjectSummary(must(groups[0]))).toBe("2 panels")
    expect(subjectSummary(must(groups[1]))).toBe("Errors")
    expect(subjectSummary(must(groups[2]))).toBeNull()
    expect(
      subjectSummary({
        kind: "variable_failed",
        message: null,
        subjects: ["Variable a", "Variable b"],
      })
    ).toBe("2 variables")
  })

  it("summarises a list cell as its first group and the rest", () => {
    expect(healthCellText(item({ problems: [] }))).toBeNull()
    expect(
      healthCellText(item({ problems: [failing, empty, unopened] }))
    ).toEqual({
      group: {
        kind: "query_failed",
        message: "bad query",
        subjects: ["Latency"],
      },
      more: 1,
    })
  })
})

describe("problemText", () => {
  it.each([
    [{ kind: "no_data", message: "ignored" }, "No data in the last 7 days."],
    [
      { kind: "query_failed", message: "parse error at 3" },
      "Parse error at 3.",
    ],
    [{ kind: "duplicate_title", message: null }, null],
  ] as const)("describes %j", (value, text) => {
    expect(problemText(value)).toBe(text)
  })
})

describe("isHealthy", () => {
  it.each([
    [item({ state: "healthy", problems: [unopened] }), true],
    [item({ checked_at: null, problems: [] }), false],
    [item({ skipped: "depends_on_viewer", problems: [] }), false],
    [item({ state: "outdated", problems: [] }), false],
    [item({ problems: [failing] }), false],
    [
      item({ problems: [], repair: { outcome: "running", state: "running" } }),
      false,
    ],
  ])("decides %#", (value, healthy) => {
    expect(isHealthy(value)).toBe(healthy)
  })
})

describe("repairs", () => {
  it("offers repair only to editors with repairable problems", () => {
    expect(canRepair(item({ problems: [failing] }))).toBe(true)
    expect(canRepair(item({ problems: [duplicate] }))).toBe(false)
    expect(canRepair(item({ can_edit: false, problems: [failing] }))).toBe(
      false
    )
    expect(repairLabel([failing, empty])).toBe("Repair all")
    expect(repairLabel([failing, duplicate])).toBe("Repair")
  })

  it.each([
    [
      { outcome: "queued" },
      true,
      { kind: "queued" },
      { tone: "running", label: "Repair queued" },
    ],
    [
      { outcome: "running" },
      true,
      { kind: "running" },
      { tone: "running", label: "Repairing" },
    ],
    [
      { outcome: "proposed" },
      true,
      { kind: "proposed" },
      { tone: "none", label: "Repair proposed" },
    ],
    [
      { outcome: "repaired", version: 4 },
      true,
      { kind: "repaired", version: 4 },
      { tone: "ok", label: "Repaired" },
    ],
    [
      { outcome: "failed", error: "agent gave up" },
      false,
      {
        kind: "failed",
        error: "Agent gave up.",
        canRetry: true,
        disabledReason: "No agent is configured",
      },
      { tone: "critical", label: "Repair failed" },
    ],
    [
      { outcome: "failed", error: null },
      true,
      { kind: "failed", error: null, canRetry: true, disabledReason: null },
      { tone: "critical", label: "Repair failed" },
    ],
    [
      { outcome: "repaired", version: null },
      true,
      { kind: "repair", disabledReason: null },
      null,
    ],
    [
      { outcome: "still_failing" },
      false,
      { kind: "repair", disabledReason: "No agent is configured" },
      null,
    ],
  ] as const)("reads repair %j", (repair, agent, action, status) => {
    const value = item({ problems: [failing], repair })
    expect(repairAction(value, agent)).toEqual(action)
    expect(repairStatus(repairAction(value, agent))).toEqual(status)
  })

  it("offers to open a dashboard with nothing to repair", () => {
    expect(repairAction(item({ problems: [duplicate] }), true)).toEqual({
      kind: "open",
    })
  })

  it.each([
    [
      { queued: [{ dashboard_id: "d1", request_id: "r1" }], skipped: [] },
      /^Repair queued\./,
    ],
    [{ queued: [], skipped: [] }, /^No repair queued\.$/],
    [
      { queued: [], skipped: [{ dashboard_id: "d1", reason: "active" }] },
      /already queued or running/,
    ],
    [
      { queued: [], skipped: [{ dashboard_id: "d1", reason: "provisioned" }] },
      /starter dashboard/,
    ],
    [
      {
        queued: [],
        skipped: [{ dashboard_id: "d1", reason: "forbidden_role" }],
      },
      /cannot edit/,
    ],
  ] as const)("explains the outcome %#", (outcome, text) => {
    expect(
      repairOutcomeText({
        queued: [...outcome.queued],
        skipped: [...outcome.skipped],
      })
    ).toMatch(text)
  })
})

describe("summaries and the job", () => {
  it("lists only nonzero counts", () => {
    expect(
      summaryLabels({
        dashboards: 9,
        failing: 1,
        query_failed: 1,
        variable_failed: 0,
        no_data: 2,
        duplicate_titles: 0,
        unopened: 3,
      })
    ).toEqual([
      { tone: "critical", label: "1 dashboard failing" },
      { tone: "warning", label: "2 dashboards without data" },
      { tone: "none", label: "3 dashboards not opened in 90 days" },
    ])
  })

  it.each([
    [
      job({ last_outcome: "failed" }),
      { tone: "critical", label: "Last run failed" },
    ],
    [
      job({ last_outcome: "interrupted" }),
      { tone: "warning", label: "Last run was interrupted" },
    ],
    [job({ last_outcome: "failed", running: true }), null],
    [job({ last_outcome: "succeeded" }), null],
  ])("reports the last run %#", (value, label) => {
    expect(lastRunProblem(value)).toEqual(label)
  })

  it.each([
    [
      "an active repair",
      undefined,
      [item({ repair: { outcome: "queued" } })],
      null,
      0,
      true,
    ],
    ["no job", undefined, [], null, 0, false],
    ["a running job", job({ running: true }), [], null, 0, true],
    ["no run asked", job(), [], null, 0, false],
    [
      "a run that already started",
      job({ last_started_at: "s2" }),
      [],
      { previousStart: "s1", at: 0 },
      1000,
      false,
    ],
    [
      "a run not started yet",
      job(),
      [],
      { previousStart: "s1", at: 0 },
      59_999,
      true,
    ],
    [
      "a run that never started",
      job(),
      [],
      { previousStart: "s1", at: 0 },
      60_000,
      false,
    ],
  ] as const)("polls for %s: %s", (_name, value, items, run, now, poll) => {
    expect(pollHealth(value, items, run, now)).toBe(poll)
  })
})
