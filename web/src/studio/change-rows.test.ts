import { describe, expect, it } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture } from "@/test/api-fixtures"
import { must } from "@/test/must"

import {
  itemsDiff,
  rowValue,
  unchangedRows,
  type ChangeRow,
} from "./change-rows"

function row(patch: Partial<ChangeRow>): ChangeRow {
  return fixture(componentSchemas.CustomAgentChangeRow, {
    field: "name",
    state: "changed",
    before: null,
    after: null,
    trigger_id: null,
    trigger_index: null,
    ...patch,
  })
}

describe("itemsDiff", () => {
  it("keeps what stayed, marks what came and lists what went last", () => {
    expect(itemsDiff(["a", "b"], ["b", "c"])).toEqual([
      { key: "b", status: "kept" },
      { key: "c", status: "added" },
      { key: "a", status: "removed" },
    ])
  })
})

describe("rowValue", () => {
  it("reads a name or instructions as its new text", () => {
    expect(rowValue(row({ field: "name", after: "Guardian" }))).toEqual({
      field: "name",
      text: "Guardian",
    })
    expect(rowValue(row({ field: "instructions", after: 4 }))).toBeNull()
  })

  it("keys reads, tools and tell by what they are", () => {
    expect(
      rowValue(
        row({
          field: "reads",
          state: "added",
          before: { datasource_uids: [], folder_ids: ["f1"] },
          after: { datasource_uids: ["prom"], folder_ids: ["f1"] },
        })
      )
    ).toEqual({
      field: "reads",
      items: [
        { key: "datasource:prom", status: "added" },
        { key: "folder:f1", status: "kept" },
      ],
    })
    expect(
      rowValue(row({ field: "tools", before: ["a"], after: ["b"] }))
    ).toEqual({
      field: "tools",
      items: [
        { key: "b", status: "added" },
        { key: "a", status: "removed" },
      ],
    })
    expect(
      rowValue(
        row({
          field: "tell",
          before: { user_ids: ["u1"], team_ids: [] },
          after: { user_ids: ["u1"], team_ids: ["t1"] },
        })
      )
    ).toEqual({
      field: "tell",
      items: [
        { key: "user:u1", status: "kept" },
        { key: "team:t1", status: "added" },
      ],
    })
  })

  it("reads a model and a budget from their after value", () => {
    expect(
      rowValue(row({ field: "model", after: { model: "m1", effort: null } }))
    ).toEqual({ field: "model", model: "m1", effort: null })
    expect(
      rowValue(
        row({
          field: "budget",
          after: { cost_cap_usd: 2, monthly_cap_usd: 50 },
        })
      )
    ).toEqual({ field: "budget", costCapUsd: 2, monthlyCapUsd: 50 })
    expect(
      rowValue(
        row({
          field: "budget",
          after: { cost_cap_usd: null, monthly_cap_usd: null },
        })
      )
    ).toEqual({ field: "budget", costCapUsd: null, monthlyCapUsd: null })
  })

  it("reads an added trigger from after and a removed one from before", () => {
    const hourly = {
      kind: "schedule",
      schedule: { interval_seconds: 3600 },
    }
    expect(
      rowValue(row({ field: "trigger", state: "added", after: hourly }))
    ).toEqual({ field: "trigger", trigger: hourly })
    expect(
      rowValue(row({ field: "trigger", state: "removed", before: hourly }))
    ).toEqual({ field: "trigger", trigger: hourly })
    expect(
      rowValue(row({ field: "trigger", state: "added", after: { kind: 1 } }))
    ).toBeNull()
  })

  it("gives nothing for a value of the wrong shape", () => {
    expect(rowValue(row({ field: "budget", after: "free" }))).toBeNull()
    expect(
      rowValue(row({ field: "reads", before: null, after: {} }))
    ).toBeNull()
  })
})

describe("unchangedRows", () => {
  const hourly = {
    kind: "schedule" as const,
    schedule: { interval_seconds: 3600 },
  }
  const daily = {
    kind: "schedule" as const,
    schedule: { interval_seconds: 86400 },
  }
  const draft = fixture(componentSchemas.CustomAgentDraft, {
    name: "Checkout",
    instructions: "Watch it.",
    datasource_uids: ["prom"],
    folder_ids: [],
    tools: ["query_range"],
    tell_user_ids: [],
    tell_team_ids: [],
    model: null,
    effort: null,
    cost_cap_usd: 1,
    monthly_cap_usd: 20,
    triggers: [hourly, daily],
  })

  it("lists every field and trigger a change leaves alone, as rows that rowValue reads", () => {
    const rows = unchangedRows(draft, [])
    expect(rows.map((r) => r.field)).toEqual([
      "name",
      "instructions",
      "reads",
      "tools",
      "tell",
      "model",
      "budget",
      "trigger",
      "trigger",
    ])
    expect(rows.map((r) => r.trigger_index)).toEqual([
      null,
      null,
      null,
      null,
      null,
      null,
      null,
      0,
      1,
    ])
    expect(rowValue(must(rows[2]))).toEqual({
      field: "reads",
      items: [{ key: "datasource:prom", status: "kept" }],
    })
    expect(rowValue(must(rows[8]))).toEqual({
      field: "trigger",
      trigger: daily,
    })
  })

  it("leaves out the fields a row moves and the triggers it adds", () => {
    const moved = [
      row({ field: "name", after: "Guardian" }),
      row({ field: "trigger", state: "added", after: daily, trigger_index: 1 }),
      row({ field: "trigger", state: "removed", before: hourly }),
    ]
    const rows = unchangedRows(draft, moved)
    expect(rows.map((r) => r.field)).toEqual([
      "instructions",
      "reads",
      "tools",
      "tell",
      "model",
      "budget",
      "trigger",
    ])
    expect(rows.at(-1)?.trigger_index).toBe(0)
  })
})
