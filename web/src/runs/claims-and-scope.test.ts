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

import {
  captionWindow,
  causeRow,
  claimEvidenceLabel,
  claimParts,
  datasourceNames,
  evidenceItems,
  evidenceNumeral,
  leadItem,
  leadMoment,
  leadParts,
  leadSentence,
  momentText,
  notCheckedLine,
  panelDatasource,
  refusedText,
  ruledOutItems,
  startsWithText,
  strengthDetail,
  strengthText,
  textParts,
} from "./claims-model"

type Finding = ReturnType<typeof componentSchemas.Finding.parse>
type Cause = ReturnType<typeof componentSchemas.FindingCause.parse>

function finding(patch: Partially<Finding>): Finding {
  return fixture(componentSchemas.Finding, {
    from: "2026-12-01T10:00:00Z",
    to: "2026-12-01T11:00:00Z",
    markdown: "",
    evidence: [],
    ...patch,
  })
}

function cause(patch: Partially<Cause>): Cause {
  return fixture(componentSchemas.FindingCause, {
    stated: true,
    relation: "independent",
    mechanism: "",
    trigger: null,
    onset: null,
    evidence: { panels: [], facts: [], trace_ids: [], queries: [] },
    ...patch,
  })
}

const now = new Date("2026-12-01T12:00:00Z")

describe("claims", () => {
  it("labels evidence by its number and its own window", () => {
    const items = evidenceItems(
      finding({
        evidence: [
          { id: "evidence-3", title: "Errors" },
          { title: "" },
          { id: "custom" },
        ],
        evidence_windows: [
          { panel_id: "evidence-3", from: "a", to: "b", own: true },
        ],
      })
    )
    expect(items).toEqual([
      {
        id: "evidence-3",
        label: "E3",
        title: "Errors",
        from: "a",
        to: "b",
        own: true,
      },
      {
        id: "evidence-2",
        label: "E2",
        title: "Evidence 2",
        from: "2026-12-01T10:00:00Z",
        to: "2026-12-01T11:00:00Z",
        own: false,
      },
      {
        id: "custom",
        label: "E3",
        title: "Evidence 3",
        from: "2026-12-01T10:00:00Z",
        to: "2026-12-01T11:00:00Z",
        own: false,
      },
    ])
    expect(claimEvidenceLabel("evidence-3", items)).toBe("E3")
    expect(claimEvidenceLabel("gone", items)).toBe("gone")
    expect(evidenceNumeral("E12")).toBe("12")
  })

  it("names datasources from what was and was not checked", () => {
    const names = datasourceNames(
      {
        checked_datasources: [
          { uid: "a", name: "Prom" },
          { uid: "b", name: null },
        ],
        not_checked: [
          {
            name: "c",
            datasource: "c",
            datasource_name: "Loki",
            reason: "no_access",
            note: null,
          },
        ],
      },
      new Map([["b", "Fallback"]])
    )
    expect([...names]).toEqual([
      ["b", "Fallback"],
      ["a", "Prom"],
      ["c", "Loki"],
    ])
    expect(
      notCheckedLine(
        { name: "c", datasource: "c", reason: "timed_out", note: null },
        names
      )
    ).toEqual({ name: "Loki", why: "timed out" })
    expect(
      notCheckedLine(
        {
          name: "Tempo",
          datasource: null,
          reason: "unreachable",
          note: "down since 9",
        },
        names
      )
    ).toEqual({ name: "Tempo", why: "down since 9" })
  })

  it.each([
    [0, null],
    [
      1,
      "1 read was refused before the answer was saved, so counts may be partial.",
    ],
    [
      3,
      "3 reads were refused before the answer was saved, so counts may be partial.",
    ],
  ])("words %i refused reads", (count, text) => {
    expect(refusedText(count)).toBe(text)
  })

  it.each([
    [undefined, null],
    [0, "Not confirmed by any read"],
    [1, "Confirmed by 1 read"],
    [4, "Confirmed by 4 reads"],
  ])("words a strength of %s", (strength, text) => {
    expect(
      strengthText(strength === undefined ? finding({}) : finding({ strength }))
    ).toBe(text)
  })

  it("marks figures, code and identifiers inside a claim", () => {
    expect(
      claimParts({
        text: "p95 of `checkout` rose to 840 ms in pod_a",
        figures: [{ text: "840 ms" }, { text: "" }, { text: "missing" }],
      })
    ).toEqual([
      { kind: "text", text: "p95 of " },
      { kind: "code", text: "checkout" },
      { kind: "text", text: " rose to " },
      { kind: "figure", text: "840 ms" },
      { kind: "text", text: " in " },
      { kind: "code", text: "pod_a" },
    ])
    expect(
      textParts("3 in 1,000 calls took 2.5s", [], true)
        .filter((part) => part.kind === "figure")
        .map((part) => part.text)
    ).toEqual(["3 in 1,000", "2.5s"])
    expect(
      leadParts("errors at 12%", [{ figures: [{ text: "12%" }] }])
    ).toEqual([
      { kind: "text", text: "errors at " },
      { kind: "figure", text: "12%" },
    ])
  })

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
    ).toHaveLength(200)
  })

  it("finds the datasource of an evidence panel", () => {
    expect(panelDatasource({ datasource: "a" })).toBe("a")
    expect(panelDatasource({ queries: [{}, { datasource: "b" }] })).toBe("b")
    expect(panelDatasource({ queries: [{}] })).toBeNull()
    expect(panelDatasource({ queries: "x" })).toBeNull()
    expect(panelDatasource(null)).toBeNull()
  })

  it("words moments and windows against today", () => {
    expect(momentText("2026-12-01T09:05:00Z", "UTC", now)).toBe("09:05")
    expect(momentText("2026-11-30T09:05:00Z", "UTC", now)).toBe("30 Nov 09:05")
    expect(momentText("2025-11-30T09:05:00Z", "UTC", now)).toBe(
      "30 Nov 2025 09:05"
    )
    expect(momentText("now-1h", "UTC", now)).toBe("now-1h")
    expect(
      captionWindow("2026-12-01T09:00:00Z", "2026-12-01T10:00:00Z", "UTC", now)
    ).toBe("09:00 to 10:00")
    expect(
      captionWindow("2026-11-30T23:00:00Z", "2026-12-01T01:00:00Z", "UTC", now)
    ).toBe("30 Nov 23:00 to 01:00")
    expect(captionWindow("now-1h", "now", "UTC", now)).toBeNull()
  })

  it.each([
    [{ kind: "deploy", key: "api", value: "v2" }, "deploy api v2 at 09:00"],
    [{ kind: "deploy", key: "api", value: null }, "deploy api at 09:00"],
    [
      { kind: "feature_flag", key: "beta", value: "on" },
      "flag beta set to on at 09:00",
    ],
    [{ kind: "feature_flag", key: "beta", value: null }, "flag beta at 09:00"],
    [
      { kind: "config_value", key: "pool", value: "5" },
      "pool set to 5 at 09:00",
    ],
    [{ kind: "config_value", key: "pool", value: null }, "pool at 09:00"],
    [{ kind: "traffic", key: "spike", value: "3x" }, "spike 3x at 09:00"],
    [{ kind: "traffic", key: "spike", value: null }, "spike at 09:00"],
    [null, "Started at 09:00"],
  ] as const)("words the moment a %j cause started", (trigger, label) => {
    const lead = leadMoment(
      finding({
        onset: null,
        causes: [cause({ onset: "2026-12-01T09:00:00Z", trigger })],
      }),
      "UTC",
      now
    )
    expect(lead?.label).toBe(label)
  })

  it("has no lead moment without a time", () => {
    expect(
      leadMoment(finding({ onset: null, causes: [] }), "UTC", now)
    ).toBeNull()
    expect(leadMoment(finding({ onset: "soon" }), "UTC", now)).toBeNull()
  })

  it("picks the root cause's chart to lead with", () => {
    const items = evidenceItems(
      finding({
        evidence: [
          { id: "evidence-1" },
          { id: "evidence-2" },
          { id: "evidence-3" },
        ],
      })
    )
    const root = cause({
      relation: "knock_on",
      evidence: {
        panels: ["evidence-3"],
        facts: [],
        trace_ids: [],
        queries: [],
      },
    })
    const stated = cause({
      evidence: {
        panels: ["evidence-2"],
        facts: [],
        trace_ids: [],
        queries: [],
      },
    })
    expect(
      leadItem(finding({ causes: [root, stated] }), items, () => true)?.id
    ).toBe("evidence-2")
    expect(
      leadItem(
        finding({
          causes: [],
          claims: [
            {
              text: "",
              figures: [],
              evidence: ["evidence-3"],
              inferred: false,
            },
          ],
        }),
        items,
        (id) => id === "evidence-1"
      )?.id
    ).toBe("evidence-1")
    expect(leadItem(finding({ causes: [] }), [], () => true)).toBeNull()
  })

  it("summarises the root cause with its own evidence or the first claim's", () => {
    const claims = [
      { text: "", figures: [], evidence: ["evidence-9"], inferred: true },
      { text: "", figures: [], evidence: ["evidence-1"], inferred: false },
    ]
    const root = {
      component: "db",
      kind: "resource" as const,
      summary: "Pool exhausted",
    }
    expect(causeRow(finding({ root_cause: null }))).toBeNull()
    expect(
      causeRow(
        finding({
          root_cause: root,
          causes: [cause({ mechanism: " pool exhausted " })],
          claims,
        })
      )
    ).toEqual({
      summary: "Pool exhausted",
      mechanism: null,
      evidence: ["evidence-1"],
    })
    expect(
      causeRow(
        finding({
          root_cause: root,
          causes: [
            cause({
              mechanism: "Too many workers",
              evidence: {
                panels: ["evidence-2"],
                facts: [],
                trace_ids: [],
                queries: [],
              },
            }),
          ],
        })
      )
    ).toEqual({
      summary: "Pool exhausted",
      mechanism: "Too many workers",
      evidence: ["evidence-2"],
    })
  })

  it("lists confirmed detail and ruled out hypotheses", () => {
    const hypotheses = [
      {
        text: "Deploy",
        status: "confirmed" as const,
        evidence: ["evidence-1"],
        detail: "Matches the rollout",
      },
      {
        text: "DNS",
        status: "ruled_out" as const,
        evidence: ["evidence-2"],
        detail: null,
      },
    ]
    expect(strengthDetail(finding({ hypotheses }))).toEqual({
      text: "Matches the rollout",
      evidence: ["evidence-1"],
    })
    expect(strengthDetail(finding({ hypotheses: [] }))).toBeNull()
    expect(ruledOutItems(finding({ hypotheses }))).toEqual([
      { text: "DNS", evidence: ["evidence-2"] },
    ])
    expect(
      ruledOutItems(finding({ hypotheses: [], ruled_out: ["Cache"] }))
    ).toEqual([{ text: "Cache", evidence: [] }])
  })

  it.each([
    [
      { cause: true, evidence: "E1", ledger: true },
      "The observation starts with the cause, E1 and the ledger.",
    ],
    [
      { cause: true, evidence: null, ledger: false },
      "The observation starts with the cause.",
    ],
    [{ cause: false, evidence: "E1", ledger: true }, null],
  ])("says what the observation starts with (%j)", (parts, text) => {
    expect(startsWithText(parts)).toBe(text)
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
