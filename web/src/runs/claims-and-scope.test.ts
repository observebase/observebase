import { describe, expect, it } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { must } from "@/panels/must"
import {
  asOfShort,
  asOfText,
  datasourcesInScope,
  datasourcesText,
  draftOf,
  healthOf,
  healthyOfText,
  readAsOf,
  replayText,
  scopeInputOf,
  servicesText,
  signalWindowOf,
  toggled,
  turnScopeOf,
  unhealthyText,
  windowClock,
  windowLabel,
  type ScopeDraft,
} from "@/scope/scope"
import { fixture, type Partially } from "@/test/api-fixtures"

import { leadSentence, panelDatasource } from "./claims-model"

type Finding = ReturnType<typeof componentSchemas.Finding.parse>

function finding(patch: Partially<Finding>): Finding {
  return fixture(componentSchemas.Finding, {
    from: "2026-12-01T10:00:00Z",
    to: "2026-12-01T11:00:00Z",
    markdown: "",
    evidence: [],
    ...patch,
  })
}

const now = new Date("2026-12-01T12:00:00Z")

describe("claims", () => {
  it("leads with the first line unless a claim repeats it", () => {
    const claims = [
      { text: "Errors rose", figures: [], evidence: [], inferred: false },
    ]
    expect(
      leadSentence(
        finding({ markdown: "\n## **Checkout broke**\nmore", claims })
      )
    ).toBe("Checkout broke")
    expect(
      leadSentence(finding({ markdown: "errors  ROSE", claims }))
    ).toBeNull()
    expect(leadSentence(finding({ markdown: "text", claims: [] }))).toBeNull()
    expect(leadSentence(finding({ markdown: "\n\n", claims }))).toBeNull()
    expect(leadSentence(finding({ markdown: "#", claims }))).toBeNull()
    expect(
      leadSentence(finding({ markdown: "x".repeat(250), claims }))
    ).toHaveLength(250)
  })

  it("finds the datasource of an evidence panel", () => {
    expect(panelDatasource({ datasource: "a" })).toBe("a")
    expect(panelDatasource({ queries: [{}, { datasource: "b" }] })).toBe("b")
    expect(panelDatasource({ queries: [{}] })).toBeNull()
    expect(panelDatasource({ queries: "x" })).toBeNull()
    expect(panelDatasource(null)).toBeNull()
  })
})

function draft(patch: Partial<ScopeDraft> = {}): ScopeDraft {
  return {
    from: "now-1h",
    to: "now",
    timeZone: "UTC",
    asOf: null,
    datasourceUids: [],
    services: [],
    ...patch,
  }
}

describe("scope", () => {
  it("reads and writes a chat's scope", () => {
    expect(draftOf(null, "Asia/Kolkata")).toEqual(
      draft({ timeZone: "Asia/Kolkata" })
    )
    const scope = fixture(componentSchemas.Scope, {
      from: null,
      to: null,
      time_zone: null,
      as_of: "1700000000000",
      datasource_uids: ["a"],
      services: ["api"],
    })
    expect(draftOf(scope, "UTC")).toEqual(
      draft({ asOf: "1700000000000", datasourceUids: ["a"], services: ["api"] })
    )
    expect(scopeInputOf(draft())).toEqual({
      from: "now-1h",
      to: "now",
      time_zone: "UTC",
    })
    expect(
      scopeInputOf(draft({ asOf: "1", datasourceUids: ["a"], services: ["s"] }))
    ).toEqual({
      from: "now-1h",
      to: "now",
      time_zone: "UTC",
      as_of: "1",
      datasource_uids: ["a"],
      services: ["s"],
    })
    expect(turnScopeOf(draft({ asOf: "1" }))).toMatchObject({ asOf: "1" })
    expect(turnScopeOf(draft())).not.toHaveProperty("asOf")
    expect([
      signalWindowOf(draft()),
      signalWindowOf(draft({ to: "now-5m" })),
      signalWindowOf(draft({ from: "now-0m" })),
    ]).toEqual(["1h", undefined, undefined])
    expect(toggled(["a"], "b")).toEqual(["a", "b"])
    expect(toggled(["a", "b"], "a")).toEqual(["b"])
  })

  const status = (
    patch: Partially<ReturnType<typeof componentSchemas.DatasourceStatus.parse>>
  ) =>
    fixture(componentSchemas.DatasourceStatus, {
      source: "file",
      healthy: true,
      health_state: "healthy",
      ...patch,
    })

  it.each([
    [{ health_state: "healthy" }, { word: "healthy", tone: "ok" }],
    [
      { health_state: "healthy", slow: true },
      { word: "slow", tone: "warning" },
    ],
    [
      { health_state: "failing", failure_kind: "transient" },
      { word: "unreachable", tone: "critical" },
    ],
    [{ health_state: "rechecking" }, { word: "failing", tone: "critical" }],
    [{ health_state: "unchecked" }, { word: "unchecked", tone: "none" }],
  ] as const)("words datasource health %j", (patch, health) => {
    expect(healthOf(status(patch))).toEqual(health)
  })

  it("summarises the datasources and services in scope", () => {
    const all = [
      status({ uid: "a", name: "Prom" }),
      status({ uid: "b", name: "Loki", health_state: "failing" }),
      status({ uid: "c", name: "Tempo", slow: true }),
    ]
    expect(datasourcesInScope(draft(), all)).toHaveLength(3)
    expect(
      datasourcesInScope(draft({ datasourceUids: ["b"] }), all).map(
        (item) => item.uid
      )
    ).toEqual(["b"])
    expect(healthyOfText(all)).toBe("1 of 3")
    expect(unhealthyText(all)).toBe("Loki failing")
    expect(unhealthyText([all[0]].map(must))).toBeNull()
    expect([
      servicesText([]),
      servicesText(["a"]),
      servicesText(["a", "b"]),
      servicesText(["a", "b", "c"]),
    ]).toEqual(["All services", "a", "a, b", "a +2"])
    expect([
      datasourcesText(1, 1),
      datasourcesText(3, 3),
      datasourcesText(1, 3),
    ]).toEqual(["1 datasource", "3 datasources", "1 of 3 datasources"])
  })

  it("words replay moments and windows", () => {
    const asOf = String(Date.parse("2026-11-14T09:00:00Z"))
    expect(asOfShort(asOf, "UTC")).toBe("14 Nov 09:00")
    expect(asOfShort("soon", "UTC")).toBe("soon")
    expect(asOfText(asOf, "UTC")).toBe("14 Nov 09:00 UTC")
    expect(asOfText("soon", "UTC")).toBe("soon")
    expect(replayText(asOf, "UTC")).toMatch(
      /^Replaying as of 14 Nov 09:00 UTC\. Every query/
    )
    expect(windowLabel(draft({ asOf }))).toBe("As of 14 Nov 09:00")
    expect(windowLabel(draft({ from: "now-15m" }))).toBe("Last 15m")
    expect(windowLabel(draft({ from: "now-1d/d", to: "now-1d/d" }))).toMatch(
      /\S/
    )
    expect(windowLabel(draft({ from: "2026-01-01T00:00:00Z" }))).toBeNull()
    expect(windowClock(draft(), now.getTime())).toBe("11:00 to 12:00")
    expect(windowClock(draft({ from: "now-2d" }), now.getTime())).toBe(
      "29 Nov 12:00 to 12:00"
    )
    expect(windowClock(draft({ asOf }), now.getTime())).toBe("08:00 to 09:00")
    expect(
      windowClock(draft({ timeZone: "America/New_York" }), now.getTime())
    ).toBe("06:00 to 07:00 EST")
    expect(windowClock(draft({ from: "bad" }), now.getTime())).toMatch(/\S/)
  })

  it.each([
    ["", { problem: "Enter a date and time, like 2026-11-14 09:00." }],
    ["now-1h", { problem: "Enter a date and time, like 2026-11-14 09:00." }],
    ["2030-01-01 00:00", { problem: "Pick a time in the past." }],
    ["2026-11-14 09:00", { value: String(Date.parse("2026-11-14T09:00:00Z")) }],
  ])("reads the replay moment %j", (input, read) => {
    expect(readAsOf(input, "UTC", now.getTime())).toEqual(read)
  })

  it("reports an unreadable replay moment", () => {
    expect(readAsOf("tomorrowish", "UTC", now.getTime())).toHaveProperty(
      "problem"
    )
  })
})
