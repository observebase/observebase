import { describe, expect, it } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture } from "@/test/api-fixtures"

import { versionRows, type Names } from "./version-rows"

const names: Names = {
  datasource: (uid) => `ds ${uid}`,
  folder: (id) => `folder ${id}`,
  user: (id) => `user ${id}`,
  team: (id) => `team ${id}`,
  models: [{ id: "m1", label: "Sonnet" }],
}

function definition(patch: Record<string, unknown> = {}) {
  return fixture(componentSchemas.CustomAgentDefinition, {
    name: "Watcher",
    instructions: "Watch it.",
    datasource_uids: [],
    folder_ids: [],
    tools: [],
    tell_user_ids: [],
    tell_team_ids: [],
    model: null,
    effort: null,
    cost_cap_usd: 1.5,
    monthly_cap_usd: 30,
    a2a: null,
    triggers: [],
    ...patch,
  })
}

const ruleFilter = {
  datasource_uid: "prom",
  signal: "error_rate",
  service: "checkout",
  comparison: "above",
  threshold: 2,
  hold_seconds: 300,
}

describe("versionRows", () => {
  it("says nothing when nothing moved", () => {
    expect(versionRows(definition(), definition(), names)).toEqual([])
  })

  it("marks what a field gained with plus and what it lost with minus", () => {
    expect(
      versionRows(
        definition({ datasource_uids: ["a"], tools: ["x"] }),
        definition({
          datasource_uids: ["a", "b"],
          folder_ids: ["f"],
          tools: [],
          tell_team_ids: ["t"],
        }),
        names
      )
    ).toEqual([
      { mark: "+", text: "Reads: ds b" },
      { mark: "+", text: "Reads: folder f" },
      { mark: "-", text: "Tools: x" },
      { mark: "+", text: "Tell: team t" },
    ])
  })

  it("marks a changed value with a tilde", () => {
    expect(
      versionRows(
        definition(),
        definition({
          name: "Guardian",
          instructions: "Watch more.",
          model: "m1",
          effort: "high",
          cost_cap_usd: 2,
          monthly_cap_usd: 40,
        }),
        names
      )
    ).toEqual([
      { mark: "~", text: "Name: Watcher to Guardian" },
      { mark: "~", text: "Instructions changed" },
      { mark: "~", text: "Model: Server default to Sonnet · High" },
      { mark: "~", text: "Budget per run: $1.50 to $2.00" },
      { mark: "~", text: "Budget per month: $30.00 to $40.00" },
    ])
  })

  it("names an amount that is turned off or set again", () => {
    expect(
      versionRows(
        definition({ monthly_cap_usd: null }),
        definition({ cost_cap_usd: null }),
        names
      )
    ).toEqual([
      { mark: "~", text: "Budget per run: $1.50 to no limit" },
      { mark: "~", text: "Budget per month: no limit to $30.00" },
    ])
  })

  it("follows triggers by id and words them as the Wakes on rows are", () => {
    const rule = {
      id: "t1",
      kind: "rule",
      filter: ruleFilter,
      cooldown_seconds: 60,
    }
    const hourly = {
      id: "t2",
      kind: "schedule",
      filter: { interval_seconds: 3600 },
      cooldown_seconds: 0,
    }
    expect(
      versionRows(
        definition({ triggers: [hourly] }),
        definition({ triggers: [rule] }),
        names
      )
    ).toEqual([
      {
        mark: "+",
        text: "Wakes on: Error rate of checkout above 2% for 5 minutes",
      },
      { mark: "-", text: "Wakes on: Every hour" },
    ])
  })

  it("names a trigger by its kind when its filter cannot be read", () => {
    expect(
      versionRows(
        definition(),
        definition({
          triggers: [
            { id: "t1", kind: "rule", filter: {}, cooldown_seconds: 0 },
          ],
        }),
        names
      )
    ).toEqual([{ mark: "+", text: "Wakes on: Rule" }])
  })
})
