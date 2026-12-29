import { describe, expect, it } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { must } from "@/panels/must"
import type { ScopeDraft } from "@/scope/scope"
import { fixture } from "@/test/api-fixtures"

import {
  chatKind,
  chatStatus,
  chatWindow,
  changedCaption,
  followUpQuestions,
  movePrompts,
  moveSpark,
  moveTone,
  scopePlaceholder,
  signalCaption,
  signalReadOf,
  suggestedCaption,
  suggestionStart,
} from "./start-model"

const now = new Date("2026-12-01T12:00:00Z")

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

describe("start page", () => {
  it("reads signals only over short windows, and replays only for admins", () => {
    expect(
      signalReadOf(draft({ services: ["api"], datasourceUids: ["a"] }), false)
    ).toEqual({
      window: "1h",
      services: ["api"],
      datasources: ["a"],
      tz: "UTC",
    })
    expect(signalReadOf(draft({ asOf: "1" }), false)).toBeNull()
    expect(signalReadOf(draft({ asOf: "1" }), true)).toMatchObject({
      asOf: "1",
    })
    expect(signalReadOf(draft({ from: "now-2m" }), false)).toBeNull()
    expect(signalReadOf(draft({ from: "now-2d" }), false)).toBeNull()
    expect(signalReadOf(draft({ to: "now-1m" }), false)).toBeNull()
    expect(suggestedCaption(draft())).toBe(
      "Built from the services and signals it found"
    )
    expect(
      suggestedCaption(
        draft({ asOf: String(Date.parse("2026-11-14T09:00:00Z")) })
      )
    ).toBe("Built from what the data held as of 14 Nov 09:00 UTC")
  })

  it("turns a signal move into questions, a sparkline and a tone", () => {
    expect(
      movePrompts(
        {
          service: "api",
          label: "errors per minute",
          change: "new",
          since: "2026-12-01T09:30:00Z",
        },
        "UTC"
      )
    ).toEqual({
      investigate: "Why did api start reporting errors per minute since 09:30?",
      ask: "How did api errors per minute change against the window before?",
    })
    expect(
      movePrompts(
        { service: "api", label: "p95 latency", change: "up 3x" },
        "UTC"
      ).investigate
    ).toBe("Why is api p95 latency up 3x?")
    expect(
      moveSpark({
        points: [
          { at: "2026-12-01T09:00:00Z", value: 1 },
          { at: "bad", value: 9 },
          { at: "2026-12-01T10:00:00Z", value: 3 },
        ],
        since: "2026-12-01T09:15:00Z",
      })
    ).toEqual({
      points: [
        [Date.parse("2026-12-01T09:00:00Z"), 1],
        [Date.parse("2026-12-01T10:00:00Z"), 3],
      ],
      since: 0.25,
    })
    expect(
      moveSpark({
        points: [
          { at: "2026-12-01T09:00:00Z", value: 1 },
          { at: "2026-12-01T10:00:00Z", value: 3 },
        ],
        since: "2026-12-02T00:00:00Z",
      })?.since
    ).toBeNull()
    expect(moveSpark({ points: [] })).toBeNull()
    expect([
      moveTone({ measure: "errors_per_minute", direction: "up" }),
      moveTone({ measure: "errors_per_minute", direction: "down" }),
      moveTone({ measure: "p95_latency_ms", direction: "up" }),
      moveTone({ measure: "p95_latency_ms", direction: "down" }),
      moveTone({ measure: "requests_per_second", direction: "down" }),
      moveTone({ measure: "requests_per_second", direction: "up" }),
    ]).toEqual(["critical", "none", "warning", "none", "warning", "none"])
  })

  it("starts suggestions in their own mode", () => {
    const suggestions = [
      { kind: "ask" as const, text: "How busy?" },
      { kind: "investigate" as const, text: "Why slow?" },
    ]
    expect(followUpQuestions(suggestions)).toEqual([
      { label: "How busy?", prompt: "How busy?" },
    ])
    const suggested = (patch: object) =>
      fixture(componentSchemas.SuggestedQuestions, {
        suggestions: [{ kind: "revise", text: "Fix it", ...patch }],
      }).suggestions[0]
    expect(
      suggestionStart(
        must(suggested({ dashboard: { id: "d1", title: "API" } }))
      )
    ).toEqual({ kind: "revise", prompt: "Fix it", dashboardId: "d1" })
    expect(suggestionStart(must(suggested({})))).toEqual({
      kind: "ask",
      prompt: "Fix it",
    })
    expect(suggestionStart(must(suggested({ kind: "investigate" })))).toEqual({
      kind: "investigate",
      prompt: "Fix it",
    })
  })

  it("captions a signal home's moves with the sources read and the refresh", () => {
    expect(signalCaption(draft(), ["Loki", "Elasticsearch"], 300)).toBe(
      "Last 1 hour from Loki, Elasticsearch. Refreshes every 5 min."
    )
    expect(signalCaption(draft({ from: "now-6h" }), [], 60)).toBe(
      "Last 6 hours. Refreshes every 1 min."
    )
  })

  it("captions the moves and the composer", () => {
    expect(changedCaption(draft(), [], 60)).toBe(
      "The biggest moves in the last 1h, against the hour before."
    )
    expect(
      changedCaption(draft({ from: "now-30m" }), ["Prom", "Loki", "Tempo"], 90)
    ).toBe(
      "The biggest moves in the last 30m, against the 30 minutes before. Read from Prom, Loki and Tempo every 90 seconds."
    )
    expect(changedCaption(draft({ from: "now-2h" }), ["Prom"], 3600)).toBe(
      "The biggest moves in the last 2h, against the 2 hours before. Read from Prom every hour."
    )
    expect(changedCaption(draft({ from: "now-1d" }), ["Prom"], 120)).toBe(
      "The biggest moves in the last 1d, against the day before. Read from Prom every 2 minutes."
    )
    const asOf = String(Date.parse("2026-11-14T09:00:00Z"))
    expect(changedCaption(draft({ asOf }), ["Prom"], 60)).toBe(
      "The biggest moves in the 1h before 14 Nov 09:00 UTC, against the hour before. Read from Prom."
    )
    expect(scopePlaceholder(draft(), false)).toBe("Ask about the last 1h")
    expect(scopePlaceholder(draft({ services: ["a", "b"] }), false)).toBe(
      "Ask about a and b in the last 1h"
    )
    expect(
      scopePlaceholder(draft({ services: ["a", "b", "c", "d", "e"] }), false)
    ).toBe("Ask about a, b, c and 2 more in the last 1h")
    expect(
      scopePlaceholder(
        draft({
          services: ["a"],
          from: "2026-01-01T00:00:00Z",
          to: "2026-01-02T00:00:00Z",
        }),
        true
      )
    ).toBe("Ask about this window")
    expect(scopePlaceholder(draft({ asOf }), false)).toBe(
      "Ask about the last 1h as of 14 Nov 09:00 UTC"
    )
  })

  it.each([
    [{ dashboard_id: null, last_turn: { investigation: true } }, "investigate"],
    [{ dashboard_id: null, last_turn: null }, "ask"],
    [{ dashboard_id: "d", last_turn: { investigation: false } }, "dashboard"],
  ] as const)("classifies chat %j", (chat, kind) => {
    expect(chatKind(chat)).toBe(kind)
  })

  it.each([
    ["queued", "ask", "Running"],
    ["canceling", "ask", "Running"],
    ["input_required", "ask", "Waiting on you"],
    ["succeeded", "ask", "Answered"],
    ["succeeded", "investigate", "Answered"],
    ["succeeded", "dashboard", "Done"],
    ["failed", "ask", "Failed"],
    ["canceled", "dashboard", "Stopped"],
  ] as const)("words a %s run of a %s chat", (state, kind, word) => {
    expect(chatStatus(state, kind).word).toBe(word)
  })

  it("marks a failed run apart from a stopped one", () => {
    expect(chatStatus("failed", "ask").tone).toBe("critical")
    expect(chatStatus("canceled", "ask").tone).toBe("warning")
  })

  it.each([
    [null, null],
    [{ from: null, to: "now", time_zone: null, as_of: null }, null],
    [{ from: "now-6h", to: "now", time_zone: null, as_of: null }, "6h"],
    [
      {
        from: "now-6h",
        to: "now",
        time_zone: "UTC",
        as_of: "2026-12-01T09:00:00Z",
      },
      "6h · 09:00",
    ],
    [{ from: "now-6h", to: "now", time_zone: "UTC", as_of: "later" }, "6h"],
    [
      {
        from: "2026-11-30T09:00:00Z",
        to: "2026-11-30T10:30:00Z",
        time_zone: "UTC",
        as_of: null,
      },
      "90m · 30 Nov 10:30",
    ],
    [
      {
        from: String(Date.parse("2026-12-01T09:00:00Z")),
        to: String(Date.parse("2026-12-01T11:00:00Z")),
        time_zone: "UTC",
        as_of: null,
      },
      "2h · 11:00",
    ],
    [
      {
        from: "2026-11-29T00:00:00Z",
        to: "2026-11-30T00:00:00Z",
        time_zone: "UTC",
        as_of: null,
      },
      "1d · 30 Nov 00:00",
    ],
    [{ from: "b", to: "a", time_zone: null, as_of: null }, null],
  ])("words a chat window %j", (scope, text) => {
    expect(chatWindow(scope, now.getTime())).toBe(text)
  })
})
