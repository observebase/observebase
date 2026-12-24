import { describe, expect, it } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture } from "@/test/api-fixtures"

import {
  changeOf,
  durationSeconds,
  fieldsOf,
  formOf,
  problemsOf,
  type SettingEntry,
  type WorkspaceSettings,
} from "./workspace-settings"

function entry(
  key: SettingEntry["key"],
  value: string,
  source: SettingEntry["source"] = "default",
  environment: string | null = null
): SettingEntry {
  return { key, value, default: value, source, environment }
}

function workspace(
  settings: SettingEntry[] = [],
  dailyLimit = 0
): WorkspaceSettings {
  return fixture(componentSchemas.WorkspaceSettings, {
    name: "Acme",
    settings: [
      entry("activity_retention", "4320h"),
      entry("agent_run_timeout", "0"),
      entry("agent_run_max_cost_usd", "0"),
      entry("agent_daily_max_cost_usd", "0"),
      entry("agent_run_max_model_calls", "0"),
    ].map((each) => settings.find((s) => s.key === each.key) ?? each),
    limits: {
      datasources: 0,
      agent_runs_per_day: 0,
      daily_spend_usd: dailyLimit,
    },
  })
}

describe("durationSeconds", () => {
  it.each([
    ["0", 0],
    ["4320h", 4320 * 3600],
    ["1h30m", 5400],
    ["90s", 90],
    ["36h", 129600],
  ])("reads %s", (text, seconds) => {
    expect(durationSeconds(text)).toBe(seconds)
  })

  it.each(["", "abc", "10", "5d", "1h x"])("refuses %j", (text) => {
    expect(durationSeconds(text)).toBeNull()
  })
})

describe("the form", () => {
  it("shows retention in days and an unset limit as empty", () => {
    expect(formOf(workspace())).toEqual({
      name: "Acme",
      retention: "180",
      dailySpend: "",
      runSpend: "",
      modelCalls: "",
      runTimeout: "",
    })
  })

  it("shows a timeout in minutes and keeps spend as the server wrote it", () => {
    const form = formOf(
      workspace([
        entry("agent_run_timeout", "1h30m", "workspace"),
        entry("agent_daily_max_cost_usd", "2.5", "workspace"),
      ])
    )
    expect(form.runTimeout).toBe("90")
    expect(form.dailySpend).toBe("2.5")
  })

  it("locks a setting given in the environment and names its variable", () => {
    const fields = fieldsOf(
      workspace([
        entry(
          "agent_run_max_model_calls",
          "60",
          "environment",
          "OBSERVEBASE_AGENT_RUN_MAX_MODEL_CALLS"
        ),
      ])
    )
    expect(fields.modelCalls).toEqual({
      value: "60",
      locked: true,
      environment: "OBSERVEBASE_AGENT_RUN_MAX_MODEL_CALLS",
    })
    expect(fields.name.locked).toBe(false)
  })

  it("locks a retention that is not a whole number of days", () => {
    const fields = fieldsOf(
      workspace([entry("activity_retention", "36h", "workspace")])
    )
    expect(fields.retention).toMatchObject({ value: "36h", locked: true })
  })
})

describe("what changed", () => {
  it("is nothing for an untouched form", () => {
    const w = workspace()
    expect(changeOf(w, formOf(w))).toBeNull()
  })

  it("writes each changed field as the environment writes it", () => {
    const w = workspace()
    expect(
      changeOf(w, {
        ...formOf(w),
        name: " Acme production ",
        retention: "90",
        runTimeout: "30",
        dailySpend: "50",
        modelCalls: "40",
      })
    ).toEqual({
      name: "Acme production",
      settings: {
        activity_retention: "2160h",
        agent_run_timeout: "30m",
        agent_daily_max_cost_usd: "50",
        agent_run_max_model_calls: "40",
      },
    })
  })

  it("sends null to put an emptied field back to its default", () => {
    const w = workspace([entry("agent_daily_max_cost_usd", "50", "workspace")])
    expect(changeOf(w, { ...formOf(w), dailySpend: "" })).toEqual({
      name: null,
      settings: { agent_daily_max_cost_usd: null },
    })
  })

  it("never sends a setting from the environment", () => {
    const w = workspace([
      entry("agent_run_max_cost_usd", "3", "environment", "OBSERVEBASE_X"),
    ])
    expect(changeOf(w, { ...formOf(w), runSpend: "9" })).toBeNull()
  })
})

describe("problems", () => {
  const w = workspace([], 100)

  it("accepts the form as loaded", () => {
    expect(problemsOf(w, formOf(w))).toEqual({})
  })

  it("names each refused value", () => {
    expect(
      problemsOf(w, {
        name: " ",
        retention: "0",
        dailySpend: "abc",
        runSpend: "-1",
        modelCalls: "19",
        runTimeout: "1.5",
      })
    ).toEqual({
      name: "Enter a name.",
      retention: "Enter whole days from 1 to 3650.",
      dailySpend: "Enter an amount in dollars, like 50 or 2.5.",
      runSpend: "Enter an amount in dollars, like 2 or 0.5.",
      modelCalls: "Enter a whole number from 20 to 2000.",
      runTimeout: "Enter whole minutes, at least 1.",
    })
  })

  it("refuses a daily spend above the workspace's limit", () => {
    expect(problemsOf(w, { ...formOf(w), dailySpend: "101" }).dailySpend).toBe(
      "At most $100, the daily spend limit set for this workspace."
    )
    expect(problemsOf(w, { ...formOf(w), dailySpend: "100" })).toEqual({})
  })
})
