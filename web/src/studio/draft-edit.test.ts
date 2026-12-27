import { describe, expect, it } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture } from "@/test/api-fixtures"

import {
  budgetEdit,
  draftStatus,
  modelEdit,
  modelText,
  pickKey,
  readsEdit,
  readsOf,
  sameKeys,
  tellEdit,
  tellOf,
  triggerEdit,
} from "./draft-edit"

const every = {
  kind: "schedule",
  schedule: { interval_seconds: 3600 },
} as const
const daily = {
  kind: "schedule",
  schedule: { interval_seconds: 86400 },
} as const

describe("the reads and the users told, as picks", () => {
  it("round-trips datasources with folders, and users with teams", () => {
    const draft = fixture(componentSchemas.CustomAgentDraft, {
      datasource_uids: ["prom"],
      folder_ids: ["f1", "f2"],
      tell_user_ids: ["u1"],
      tell_team_ids: ["t1"],
    })
    const reads = readsOf(draft)
    expect(reads).toEqual(["datasource:prom", "folder:f1", "folder:f2"])
    expect(readsEdit(reads)).toEqual({
      datasource_uids: ["prom"],
      folder_ids: ["f1", "f2"],
    })
    const tell = tellOf(draft)
    expect(tell).toEqual(["user:u1", "team:t1"])
    expect(tellEdit(tell)).toEqual({
      tell_user_ids: ["u1"],
      tell_team_ids: ["t1"],
    })
    expect(readsEdit([])).toEqual({ datasource_uids: [], folder_ids: [] })
    expect(pickKey("team", "t1")).toBe("team:t1")
  })

  it("treats the same picks in another order as no change", () => {
    expect(sameKeys(["a", "b"], ["b", "a"])).toBe(true)
    expect(sameKeys(["a"], ["a", "b"])).toBe(false)
    expect(sameKeys(["a", "b"], ["a", "c"])).toBe(false)
  })
})

describe("budgetEdit", () => {
  it("sends both amounts as numbers", () => {
    expect(budgetEdit("2", "60")).toEqual({
      edit: { cost_cap_usd: 2, monthly_cap_usd: 60 },
    })
  })

  it("reads an empty amount as no limit", () => {
    expect(budgetEdit("", "60")).toEqual({
      edit: { cost_cap_usd: null, monthly_cap_usd: 60 },
    })
    expect(budgetEdit("90", " ")).toEqual({
      edit: { cost_cap_usd: 90, monthly_cap_usd: null },
    })
  })

  it("refuses an amount the server would, with the form's words", () => {
    expect(budgetEdit("0", "60")).toEqual({
      problem:
        "The budget per run is more than $0 and at most $10000. Leave it empty for no limit.",
    })
    expect(budgetEdit("1", "0")).toEqual({
      problem:
        "The budget per month is more than $0 and at most $100000. Leave it empty for no limit.",
    })
    expect(budgetEdit("90", "60")).toEqual({
      problem: "The budget per run cannot be more than the budget per month.",
    })
  })
})

describe("the model row", () => {
  const models = [{ id: "anthropic/sonnet", label: "Sonnet 5.5" }]

  it("names the model and its effort, or the server default", () => {
    expect(modelText({ model: null, effort: null }, models)).toBe(
      "Server default"
    )
    expect(
      modelText({ model: "anthropic/sonnet", effort: "medium" }, models)
    ).toBe("Sonnet 5.5 · Medium")
    expect(modelText({ model: "anthropic/sonnet", effort: null }, models)).toBe(
      "Sonnet 5.5"
    )
    expect(modelText({ model: "other/x", effort: "" }, models)).toBe("other/x")
  })

  it("clears the effort when the model is cleared", () => {
    expect(modelEdit("anthropic/sonnet", "low")).toEqual({
      model: "anthropic/sonnet",
      effort: "low",
    })
    expect(modelEdit("", "low")).toEqual({ model: "", effort: "" })
  })
})

describe("triggerEdit", () => {
  it("replaces one trigger and keeps the others in place", () => {
    expect(triggerEdit([every, every], 1, daily)).toEqual({
      triggers: [every, daily],
    })
  })
})

describe("draftStatus", () => {
  it("says who last edited the draft", () => {
    expect(draftStatus({ number: 2 })).toBe("Draft 2 · not saved")
    expect(
      draftStatus({
        number: 3,
        edited_by: { kind: "user", id: "u1", name: "Ada" },
      })
    ).toBe("Draft 3 · edited by you · not saved")
  })
})
