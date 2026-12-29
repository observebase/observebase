import { describe, expect, it } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture } from "@/test/api-fixtures"

import {
  createTriggerBody,
  emptyTriggerForm,
  triggerFormOfDraft,
  type TriggerFormState,
} from "./trigger-form-state"
import { durationText, triggerSentence } from "./trigger-text"

const id = "0a1b2c3d-0000-4000-8000-0000000000f1"

function form(patch: Partial<TriggerFormState>): TriggerFormState {
  return { ...emptyTriggerForm, ...patch }
}

describe("createTriggerBody", () => {
  it("builds an event trigger, scoped or not", () => {
    expect(
      createTriggerBody(form({ eventTypes: ["dashboard.moved"] }))
    ).toEqual({
      body: { kind: "event", event: { types: ["dashboard.moved"] } },
    })
    expect(
      createTriggerBody(
        form({
          eventTypes: ["dashboard.moved"],
          scopeKind: "observation",
          scopeId: ` ${id} `,
          cooldownMinutes: "10",
        })
      )
    ).toEqual({
      body: {
        kind: "event",
        event: { types: ["dashboard.moved"], observation_id: id },
        cooldown_seconds: 600,
      },
    })
  })

  it("keeps the alert rule that a trigger names", () => {
    const trigger = {
      kind: "event" as const,
      event: { types: ["alert.opened" as const], alert_rule_id: id },
    }
    expect(createTriggerBody(triggerFormOfDraft(trigger))).toEqual({
      body: trigger,
    })
    expect(triggerSentence(trigger, () => "")).toBe(
      "Alert opened by one alert rule"
    )
  })

  it.each([
    [form({}), "Pick at least one event type."],
    [
      form({ eventTypes: ["alert.opened"], scopeKind: "alert_rule" }),
      "Pick an alert rule.",
    ],
    [
      form({
        eventTypes: ["alert.opened", "dashboard.moved"],
        scopeKind: "alert_rule",
        scopeId: id,
      }),
      "An alert rule only opens and resolves alerts. Clear the other activity.",
    ],
    [
      form({
        eventTypes: ["dashboard.moved"],
        scopeKind: "folder",
        scopeId: "",
      }),
      "Pick a folder.",
    ],
    [
      form({
        eventTypes: ["dashboard.moved"],
        scopeKind: "dashboard",
        scopeId: "nope",
      }),
      "Paste the id of the dashboard, as it appears in its address.",
    ],
    [form({ kind: "rule" }), "Pick a datasource to read from."],
    [
      form({ kind: "rule", datasourceUid: "prom" }),
      "Name the service to watch.",
    ],
    [
      form({ kind: "rule", datasourceUid: "prom", service: "cart" }),
      "Give the threshold as a number.",
    ],
    [
      form({
        kind: "rule",
        datasourceUid: "prom",
        service: "cart",
        threshold: "5",
        holdMinutes: "-1",
      }),
      "Give how long it must hold, in minutes, or 0.",
    ],
    [
      form({ kind: "schedule", cron: "0 0 9 * * *" }),
      "Use five fields: minute, hour, day of month, month and day of week.",
    ],
    [
      form({ kind: "schedule", cron: "@daily", cooldownMinutes: "x" }),
      "Give the quiet time in minutes, or leave it empty.",
    ],
  ])("explains what is missing", (state, problem) => {
    expect(createTriggerBody(state)).toEqual({ problem })
  })

  it("builds a rule and a schedule", () => {
    expect(
      createTriggerBody(
        form({
          kind: "rule",
          datasourceUid: "prom",
          service: " cart ",
          threshold: "2.5",
          holdMinutes: "0.5",
        })
      )
    ).toEqual({
      body: {
        kind: "rule",
        rule: {
          datasource_uid: "prom",
          signal: "error_rate",
          service: "cart",
          comparison: "above",
          threshold: 2.5,
          hold_seconds: 30,
        },
      },
    })
    expect(
      createTriggerBody(
        form({
          kind: "schedule",
          cron: " 0  2 * * * ",
          timeZone: "Asia/Kolkata",
        })
      )
    ).toEqual({
      body: {
        kind: "schedule",
        schedule: { cron: "0 2 * * *", time_zone: "Asia/Kolkata" },
      },
    })
  })
})

describe("triggerSentence", () => {
  const folder = () => "Checkout"
  const base = fixture(componentSchemas.CustomAgentTrigger, {
    event: null,
    rule: null,
    schedule: null,
  })

  it("describes each kind in a plain sentence", () => {
    expect(
      triggerSentence(
        {
          ...base,
          kind: "rule",
          rule: {
            datasource_uid: "prom",
            signal: "request_rate",
            service: "cart",
            comparison: "below",
            threshold: 3,
          },
        },
        folder
      )
    ).toBe("Request rate of cart below 3 requests a second")
    expect(
      triggerSentence(
        { ...base, kind: "schedule", schedule: { interval_seconds: 60 } },
        folder
      )
    ).toBe("Every minute")
    expect(
      triggerSentence(
        {
          ...base,
          kind: "schedule",
          schedule: { cron: "0 2 * * *", time_zone: "Asia/Kolkata" },
        },
        folder
      )
    ).toBe("Every day at 02:00 (Asia/Kolkata)")
    expect(
      triggerSentence(
        {
          ...base,
          kind: "event",
          event: { types: ["dashboard.moved"], observation_id: id },
        },
        folder
      )
    ).toBe("Dashboard moved on one observation")
    expect(
      triggerSentence(
        {
          ...base,
          kind: "event",
          event: { types: ["dashboard.moved"], dashboard_id: id },
        },
        folder
      )
    ).toBe("Dashboard moved on one dashboard")
    expect(triggerSentence({ ...base, kind: "event" }, folder)).toBe("Event")
  })

  it("words durations", () => {
    expect(
      [45, 60, 120, 3600, 7200, 86400, 90].map((seconds) =>
        durationText(seconds)
      )
    ).toEqual([
      "45 seconds",
      "1 minute",
      "2 minutes",
      "1 hour",
      "2 hours",
      "1 day",
      "90 seconds",
    ])
  })
})

describe("triggerFormOfDraft", () => {
  it("reads a drafted rule back into the form and builds the same trigger", () => {
    const drafted = {
      kind: "rule",
      rule: {
        datasource_uid: "prom",
        signal: "p95_latency_ms",
        service: "checkout",
        comparison: "below",
        threshold: 1.5,
        hold_seconds: 90,
      },
      cooldown_seconds: 1800,
    } as const
    const filled = triggerFormOfDraft(drafted)
    expect(filled).toMatchObject({
      kind: "rule",
      datasourceUid: "prom",
      threshold: "1.5",
      holdMinutes: "1.5",
      cooldownMinutes: "30",
    })
    expect(createTriggerBody(filled)).toEqual({ body: drafted })
  })

  it("reads an event scope and a schedule, with no quiet time when none was drafted", () => {
    const event = triggerFormOfDraft({
      kind: "event",
      event: { types: ["dashboard.moved"], folder_id: id },
    })
    expect(event).toMatchObject({
      scopeKind: "folder",
      scopeId: id,
      cooldownMinutes: "",
    })
    expect(
      triggerFormOfDraft({
        kind: "schedule",
        schedule: { interval_seconds: 3600 },
      })
    ).toMatchObject({ kind: "schedule", cron: "", savedInterval: 3600 })
  })

  it("keeps a saved interval until a cron replaces it", () => {
    const saved = {
      kind: "schedule",
      schedule: { interval_seconds: 600 },
      cooldown_seconds: 0,
    } as const
    const filled = triggerFormOfDraft(saved)
    expect(createTriggerBody(filled)).toEqual({ body: saved })
    expect(
      createTriggerBody({ ...filled, cron: "@hourly", timeZone: "UTC" })
    ).toEqual({
      body: { ...saved, schedule: { cron: "@hourly", time_zone: "UTC" } },
    })
  })

  it("reads a cron schedule back into the form and builds the same trigger", () => {
    const saved = {
      kind: "schedule",
      schedule: { cron: "0 9 * * 1-5", time_zone: "Europe/London" },
    } as const
    expect(createTriggerBody(triggerFormOfDraft(saved))).toEqual({
      body: saved,
    })
  })
})
