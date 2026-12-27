import { describe, expect, it } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture, type Partially } from "@/test/api-fixtures"

import { customAgentLink } from "@/studio/state"

import { agentLink } from "./agent-ref"
import {
  agentSummary,
  budgetSpent,
  capText,
  isWorking,
  lastRunText,
  monthSpend,
  rowLink,
  spentShare,
} from "./agent-rows"
import type { AgentListItem } from "./queries"

function row(patch: Partially<AgentListItem>): AgentListItem {
  return fixture(componentSchemas.AgentListItem, patch)
}

const folderTitle = (id: string) => (id === "f1" ? "Payments" : "one folder")

function lastRun(patch: Partial<NonNullable<AgentListItem["last_run"]>>) {
  return {
    id: "r1",
    state: "succeeded" as const,
    result_kind: "none" as const,
    investigation: false,
    created_at: "2026-12-10T10:00:00Z",
    ...patch,
  }
}

describe("agentSummary", () => {
  it("says how a custom agent wakes and counts the triggers it leaves out", () => {
    const parts = agentSummary(
      row({
        kind: "custom",
        trigger_count: 4,
        triggers: [
          {
            kind: "rule",
            event: null,
            schedule: null,
            rule: {
              datasource_uid: "prom",
              signal: "error_rate",
              service: "checkout",
              comparison: "above",
              threshold: 5,
              hold_seconds: 300,
            },
          },
          {
            kind: "event",
            rule: null,
            schedule: null,
            event: { types: ["observation.created"], folder_id: "f1" },
          },
          {
            kind: "schedule",
            rule: null,
            event: null,
            schedule: { interval_seconds: 86400 },
          },
        ],
      }),
      folderTitle
    )
    expect(parts.map((part) => part.trigger)).toEqual([
      "rule",
      "event",
      "schedule",
      null,
    ])
    expect(parts[0]?.text).toBe("Error rate of checkout above 5% for 5 minutes")
    expect(parts[1]?.text).toMatch(/ in Payments$/)
    expect(parts[2]?.text).toBe("Every day")
    expect(parts[3]?.text).toBe("+1 more")
  })

  it.each([
    [row({ kind: "custom", trigger_count: 0 }), ["No triggers on"]],
    [row({ kind: "builtin" }), ["Answers chats, comments and mentions"]],
    [
      row({ kind: "mcp", connected_at: "2026-12-02T10:00:00Z" }),
      ["Connected 2 Dec"],
    ],
    [row({ kind: "mcp", connected_at: null }), []],
    [row({ kind: "service_account", role: null }), ["Takes runs"]],
    [
      row({ kind: "service_account", role: "editor" }),
      ["Takes runs, role Editor"],
    ],
    [
      row({
        kind: "a2a",
        endpoint_host: "agent.example",
        write_mode: "direct",
      }),
      ["agent.example · writes directly"],
    ],
    [
      row({ kind: "a2a", endpoint_host: null, write_mode: "propose" }),
      ["proposes"],
    ],
    [row({ kind: "a2a", endpoint_host: null, write_mode: null }), []],
  ])("describes %#", (agent, texts) => {
    expect(agentSummary(agent, folderTitle).map((part) => part.text)).toEqual(
      texts
    )
  })
})

describe("lastRunText", () => {
  it.each([
    [lastRun({ state: "queued" }), "Queued"],
    [lastRun({ state: "running" }), "Running"],
    [lastRun({ state: "running", investigation: true }), "Investigating"],
    [lastRun({ state: "canceling" }), "Stopping"],
    [lastRun({ state: "input_required" }), "Waiting for an answer"],
    [lastRun({ state: "failed" }), "Failed"],
    [lastRun({ state: "canceled" }), "Canceled"],
    [lastRun({ result_kind: "none" }), "Took a run"],
    [lastRun({ result_kind: "version" }), "New version"],
    [lastRun({ result_kind: "partial_version" }), "Partial version"],
    [lastRun({ result_kind: "proposal" }), "Proposal"],
    [lastRun({ result_kind: "suggestion" }), "Suggestion"],
    [lastRun({ result_kind: "observation" }), "Finding"],
    [lastRun({ result_kind: "answer" }), "Finding"],
    [lastRun({ result_kind: "draft" }), "Unsaved changes"],
  ])("names %#", (run, text) => {
    expect(lastRunText(run)).toBe(text)
  })
})

describe("isWorking", () => {
  it("is true while the agent works or its last run runs", () => {
    expect(isWorking(row({ presence: "working" }))).toBe(true)
    expect(isWorking(row({ last_run: lastRun({ state: "running" }) }))).toBe(
      true
    )
    expect(isWorking(row({ last_run: lastRun({ state: "canceling" }) }))).toBe(
      true
    )
    expect(
      isWorking(row({ presence: "listening", last_run: lastRun({}) }))
    ).toBe(false)
    expect(isWorking(row({ presence: null, last_run: null }))).toBe(false)
  })
})

describe("monthSpend", () => {
  it("counts only a custom agent's spend and never takes an unknown price as zero", () => {
    expect(monthSpend(row({ kind: "a2a", month_cost_usd: 3 }))).toEqual({
      kind: "none",
    })
    expect(
      monthSpend(
        row({
          kind: "custom",
          month_cost_usd: null,
          month_unpriced_runs: 2,
          monthly_cap_usd: null,
        })
      )
    ).toEqual({ kind: "unknown" })
    expect(
      monthSpend(
        row({
          kind: "custom",
          month_cost_usd: null,
          month_unpriced_runs: 0,
          monthly_cap_usd: 10,
        })
      )
    ).toEqual({ kind: "spent", spent: 0, cap: 10 })
    expect(
      monthSpend(
        row({ kind: "custom", month_cost_usd: 4, monthly_cap_usd: null })
      )
    ).toEqual({ kind: "spent", spent: 4, cap: null })
  })

  it("shows no spend or cap when the server leaves them out", () => {
    expect(monthSpend(row({ kind: "custom" }))).toEqual({ kind: "hidden" })
  })
})

describe("spentShare", () => {
  it.each([
    [5, 10, 50],
    [15, 10, 100],
    [-1, 10, 0],
    [1, 0, 100],
    [1, 3, 33],
  ])("takes %d of %d as %d%%", (spent, cap, share) => {
    expect(spentShare(spent, cap)).toBe(share)
  })
})

describe("capText", () => {
  it.each([
    [40, "$40"],
    [15, "$15"],
    [7.5, "$7.50"],
    [1200, "$1,200"],
  ])("writes a cap of %d as %s", (cap, text) => {
    expect(capText(cap)).toBe(text)
  })
})

describe("budgetSpent", () => {
  it.each([
    [14.99, 15, false],
    [15, 15, true],
    [16, 15, true],
    [0, 0, true],
  ])("is %d of %d spent: %s", (spent, cap, done) => {
    expect(budgetSpent(spent, cap)).toBe(done)
  })
})

describe("rowLink", () => {
  it("links each kind to its page and links no Observer or custom agent while Studio is off", () => {
    expect(rowLink(row({ kind: "builtin" }), true)).toEqual(
      agentLink({ kind: "observer" })
    )
    expect(rowLink(row({ kind: "builtin" }), false)).toBeNull()
    expect(rowLink(row({ kind: "custom", id: "s1" }), true)).toEqual(
      customAgentLink("s1")
    )
    expect(rowLink(row({ kind: "custom", id: "s1" }), false)).toBeNull()
    expect(rowLink(row({ kind: "a2a", id: "a1" }), false)).toBeNull()
    expect(rowLink(row({ kind: "mcp", grant_id: null }), true)).toBeNull()
    expect(rowLink(row({ kind: "mcp", grant_id: "g1" }), false)).not.toBeNull()
    expect(
      rowLink(row({ kind: "service_account", service_account_id: null }), true)
    ).toBeNull()
    expect(
      rowLink(row({ kind: "service_account", service_account_id: "a1" }), true)
    ).not.toBeNull()
  })
})
