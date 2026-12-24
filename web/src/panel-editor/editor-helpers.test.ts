import { describe, expect, it } from "vitest"

import { ApiError } from "@/api/errors"
import { must } from "@/panels/must"

import {
  askIdle,
  reduceAsk,
  suggestBusy,
  type AskEvent,
  type AskPhase,
} from "./ask-agent-state"
import { displayOptions } from "./display-options/index"
import {
  numberProblem,
  parseNames,
  parseNumber,
  parseTags,
} from "./display-options/parse"
import {
  entryHint,
  entryPlaceholder,
  enumDefaultLabel,
  optionText,
  parseOptionEntry,
} from "./field-options/values"
import type { EditPlan } from "@/query-editor/edit-plan"

import { matcherInsert, matcherPlan, metricInsert } from "./insert-text"
import { toggleOrdered } from "./ordered-set"
import {
  previewBlocksSave,
  inlineErrorRef,
  previewErrorText,
  previewStatusText,
  seriesCount,
} from "./preview-status"
import {
  addRow,
  hexError,
  rowsFromThresholds,
  setRowColor,
  thresholdsFromRows,
  valuesError,
  type ThresholdRow,
} from "./threshold-rows"

type Extra = {
  issues?: { path: string; code: string; message: string }[]
  ref?: string
}

function apiError(code: string, extra: Extra = {}, status = 422) {
  return new ApiError(
    status,
    code,
    `${code} problem`,
    extra.issues,
    undefined,
    undefined,
    extra.ref
  )
}

describe("field option entries", () => {
  it.each([
    ["decimals", "2", { ok: true, value: 2 }],
    ["decimals", "2.5", { ok: false }],
    ["decimals", "-1", { ok: false }],
    ["min", "-1.5", { ok: true, value: -1.5 }],
    ["min", " ", { ok: true, value: undefined }],
    ["displayName", "Errors", { ok: true, value: "Errors" }],
    ["color", "#ff0000", { ok: true, value: "#ff0000" }],
    ["color", "purple", { ok: false }],
    ["colorMode", "fixed", { ok: false }],
  ] as const)("parses %s=%j", (key, entry, result) => {
    expect(parseOptionEntry(key, entry)).toEqual(result)
  })

  it.each([
    [undefined, ""],
    ["a", "a"],
    [2, "2"],
    [true, "true"],
    [{ a: 1 }, '{"a":1}'],
  ])("shows %j as %j", (value, text) => {
    expect(optionText(value)).toBe(text)
  })

  it("describes what each entry takes", () => {
    expect(entryHint("decimals")).toMatch(/^A whole number/)
    expect(entryHint("min")).toBe("A number.")
    expect(entryHint("color")).toBe(
      "ok, info, warning, critical, text or a #rrggbb color."
    )
    expect(entryHint("timeShift")).toBe("For example 1h.")
    expect(entryHint("displayName")).toMatch(/^At most \d+ characters\.$/)
    expect(entryPlaceholder("displayName")).toBe("Series name")
    expect(entryPlaceholder("decimals")).toBe("Auto")
    expect(enumDefaultLabel("colorMode")).toMatch(/^Default/)
  })
})

describe("display option entries", () => {
  it.each([
    ["3", { min: 0, max: 10, integer: true }, 3],
    ["3.5", { min: 0, max: 10, integer: true }, null],
    ["-1", { min: 0, max: 10 }, null],
    ["0", { min: 0, max: 10, minExclusive: true }, null],
    ["11", { min: 0, max: 10 }, null],
    ["1e400", { min: -Infinity, max: Infinity }, null],
    ["-0", { min: -1, max: 1 }, 0],
    [".5", { min: 0, max: 1 }, 0.5],
  ])("reads %s under %j", (entry, rule, value) => {
    expect(parseNumber(entry, rule)).toBe(value)
  })

  it.each([
    [{ min: 1, max: 100, integer: true }, "A whole number from 1 to 100."],
    [{ min: -85, max: 85 }, "A number from -85 to 85."],
    [{ min: 0, max: 1, minExclusive: true }, "A number above 0, at most 1."],
    [{ min: 0, max: Infinity, minExclusive: true }, "A number above 0."],
    [{ min: 2, max: Infinity, integer: true }, "A whole number of at least 2."],
    [{ min: -Infinity, max: Infinity }, "A number."],
    [{ min: -Infinity, max: 5 }, "A number of at most 5."],
  ])("names the range of %j", (rule, text) => {
    expect(numberProblem(rule)).toBe(text)
  })

  it("names a finite range for the heatmap and histogram options", () => {
    const rules = [
      ...displayOptions.heatmap,
      ...displayOptions.histogram,
    ].flatMap((option) => (option.kind === "number" ? [option.rule] : []))
    expect(rules.length).toBeGreaterThan(0)
    for (const rule of rules) {
      expect(numberProblem(rule)).not.toMatch(/Infinity|NaN/)
    }
    const unbounded = rules.filter(
      (rule) => rule.min === -Infinity && rule.max === Infinity
    )
    expect(unbounded.length).toBeGreaterThan(0)
    expect(unbounded.map(numberProblem)).toEqual(
      unbounded.map(() => "A number.")
    )
  })

  it("reads tag and name lists", () => {
    expect(parseTags("prod, web,prod")).toEqual(["prod", "web"])
    expect(parseTags("Bad")).toBeNull()
    expect(parseNames("a, b, a,,")).toEqual(["a", "b"])
    expect(parseNames("x".repeat(201))).toBeNull()
  })
})

describe("threshold rows", () => {
  const rows = (
    ...entries: [ThresholdRow["color"], string, string?][]
  ): ThresholdRow[] =>
    entries.map(([color, value, hex = ""], index) => ({
      key: `k${index}`,
      color,
      value,
      hex,
    }))

  it("round-trips thresholds through rows", () => {
    const thresholds = [
      { color: "ok" },
      { value: 80, color: "critical" },
      { value: 90, color: "#123456" },
    ]
    const back = thresholdsFromRows(rowsFromThresholds(thresholds))
    expect(back).toEqual({ ok: true, thresholds })
    expect(rowsFromThresholds(undefined)).toEqual([])
    expect(thresholdsFromRows([])).toEqual({ ok: true, thresholds: null })
  })

  it.each([
    [rows(["ok", ""], ["warning", "abc"]), valuesError, 1, "value"],
    [rows(["ok", "5"], ["warning", "5"]), valuesError, 1, "value"],
    [rows(["ok", ""], ["warning", ""]), valuesError, 1, "value"],
    [rows(["custom", "", "red"]), hexError, 0, "hex"],
  ] as const)("refuses rows %#", (input, error, index, field) => {
    expect(thresholdsFromRows(input)).toEqual({
      ok: false,
      error,
      key: `k${index}`,
      field,
    })
  })

  it("adds rows with the next unused color above the highest value, up to ten", () => {
    let current = rows(["ok", ""], ["warning", "70"])
    current = addRow(current)
    expect(current.at(-1)).toMatchObject({ color: "critical", value: "71" })
    current = addRow(addRow(current))
    expect(current.at(-1)).toMatchObject({ color: "custom", hex: "#2a78d6" })
    expect(addRow(rows())).toMatchObject([{ color: "warning", value: "0" }])
    const full = Array.from({ length: 10 }, (_, i) =>
      must(rows(["ok", String(i)])[0])
    )
    expect(addRow(full)).toHaveLength(10)
  })

  it("keeps a custom color when switching to it again", () => {
    const row = must(rows(["custom", "1", "#abcdef"])[0])
    expect(setRowColor(row, "ok")).toMatchObject({ color: "ok", hex: "" })
    expect(setRowColor(row, "custom")).toMatchObject({ hex: "#abcdef" })
    expect(setRowColor({ ...row, hex: "" }, "custom")).toMatchObject({
      hex: "#2a78d6",
    })
  })
})

describe("the preview status", () => {
  it("counts number fields as series", () => {
    expect(
      seriesCount([
        {
          fields: [
            { name: "t", type: "time", values: [] },
            { name: "v", type: "number", values: [] },
          ],
        },
        { fields: [{ name: "w", type: "number", values: [] }] },
      ])
    ).toBe(2)
  })

  it.each([
    [new Error("x"), "The preview could not run.", false],
    [
      apiError("invalid_spec", {
        issues: [{ path: "/a", code: "x", message: "bad" }],
      }),
      "The draft is not valid: bad",
      true,
    ],
    [apiError("invalid_spec"), "The draft is not valid.", true],
    [
      apiError("too_many_requests", {}, 429),
      "Too many requests right now. The preview runs again in a moment.",
      false,
    ],
    [
      apiError("datasource_unavailable", {}, 502),
      "The datasource is not answering.",
      false,
    ],
    [
      apiError("datasource_unavailable", { ref: "B" }, 502),
      "Query B failed: the datasource is not answering.",
      false,
    ],
    [
      apiError("query_timeout", {}, 504),
      "The draft took too long to run.",
      false,
    ],
    [
      apiError("query_timeout", { ref: "A" }, 504),
      "Query A failed: it took too long to run.",
      false,
    ],
  ])("explains %s", (error, text, blocks) => {
    expect(previewErrorText(error)).toBe(text)
    expect(previewBlocksSave(error)).toBe(blocks)
  })

  it("shows a query's own error inline only when its row can show it", () => {
    const error = apiError("query_invalid", { ref: "A" })
    expect(inlineErrorRef(error, new Set(["A"]))).toBe("A")
    expect(inlineErrorRef(error, new Set(["B"]))).toBeUndefined()
    expect(inlineErrorRef(new Error("x"), new Set(["A"]))).toBeUndefined()
  })

  it.each([
    [{ kind: "invalid" }, "The draft is not valid yet."],
    [
      { kind: "invalid", reason: "a panel needs a title" },
      "The draft is not valid yet: a panel needs a title.",
    ],
    [{ kind: "empty", ref: "B" }, "Write query B to see a preview."],
    [{ kind: "waiting" }, "Waiting for variables."],
    [{ kind: "running" }, "Running the draft."],
    [{ kind: "error", text: "x" }, "The draft did not run."],
    [
      { kind: "error", text: "x", inlineRef: "A" },
      "Query A has an error. Fix it to run the preview.",
    ],
    [
      { kind: "ok", executedAt: "2026-12-04T10:00:00Z", series: 3 },
      /^Draft ran .+, 3 series$/,
    ],
  ] as const)("says %j", (status, text) => {
    expect(
      previewStatusText(status, Date.parse("2026-12-04T10:00:05Z"))
    ).toMatch(text)
  })
})

describe("inserting from the metrics browser", () => {
  it.each([
    [undefined, "up", "up"],
    ["prometheus", "http.requests", '{"http.requests"}'],
    ["clickhouse", "it's", "MetricName = 'it\\'s'"],
  ])("inserts the metric %s %s", (type, name, text) => {
    expect(metricInsert(type, name)).toBe(text)
  })

  it.each([
    ["prometheus", "job", 'a"b', 'job="a\\"b"'],
    ["prometheus", "dotted.label", "x\ny", '"dotted.label"="x\\ny"'],
    ["clickhouse", "Service", "a\\b", "Service = 'a\\\\b'"],
  ])("inserts the matcher %s %s", (type, label, value, text) => {
    expect(matcherInsert(type, label, value)).toBe(text)
  })

  function applied(plan: EditPlan, doc: string, from = doc.length, to = from) {
    const edit = plan(doc, from, to)
    return doc.slice(0, edit.from) + edit.insert + doc.slice(edit.to)
  }

  it.each([
    ["", 0, '{job="api"}'],
    ["up", 2, 'up{job="api"}'],
    ["up{}", 4, 'up{job="api"}'],
    ["up{}", 3, 'up{job="api"}'],
    ["up{}", 2, 'up{job="api"}'],
    ['up{env="prod"}', 14, 'up{env="prod", job="api"}'],
    ['up{env="prod",}', 15, 'up{env="prod", job="api"}'],
    ['up{env="a}b"}', 13, 'up{env="a}b", job="api"}'],
    ['{"http.requests"}', 17, '{"http.requests", job="api"}'],
    ["rate(up[5m])", 7, 'rate(up{job="api"}[5m])'],
    ['sum(rate(up{env="x"}[5m]))', 20, 'sum(rate(up{env="x", job="api"}[5m]))'],
  ])("adds a Prometheus value to %j at %i", (doc, cursor, expected) => {
    expect(applied(matcherPlan("prometheus", "job", "api"), doc, cursor)).toBe(
      expected
    )
  })

  it("leaves a ClickHouse condition where the cursor is", () => {
    expect(applied(matcherPlan("clickhouse", "Service", "api"), "WHERE ")).toBe(
      "WHERE Service = 'api'"
    )
  })

  it("keeps toggled values in the listed order", () => {
    expect(toggleOrdered(["a", "b", "c"], ["c", "x"], "a", true)).toEqual([
      "a",
      "c",
      "x",
    ])
    expect(toggleOrdered(["a", "b", "c"], ["a", "c"], "a", false)).toEqual([
      "c",
    ])
  })
})

describe("asking the agent for a panel", () => {
  const panel = {
    id: "t1",
    type: "text" as const,
    gridPos: { x: 0, y: 0, w: 1, h: 1 },
    content: "",
  }
  const started = { suggestionId: "s1", panel, prompt: "p" }
  const creating: AskPhase = { kind: "creating", panel, prompt: "p" }
  const tracking: AskPhase = { kind: "tracking", started }

  it.each<[AskPhase, AskEvent, AskPhase]>([
    [askIdle, { type: "create_started", panel, prompt: "p" }, creating],
    [creating, { type: "create_started", panel, prompt: "q" }, creating],
    [creating, { type: "refused", error: "no" }, creating],
    [
      askIdle,
      { type: "refused", error: "no" },
      { kind: "failed", error: "no", started: null },
    ],
    [creating, { type: "created", suggestionId: "s1" }, tracking],
    [askIdle, { type: "created", suggestionId: "s1" }, askIdle],
    [
      creating,
      { type: "create_failed", error: "e" },
      { kind: "failed", error: "e", started: null },
    ],
    [askIdle, { type: "create_failed", error: "e" }, askIdle],
    [
      tracking,
      { type: "poll_failed", suggestionId: "s1", error: "e" },
      { kind: "failed", error: "e", started },
    ],
    [
      tracking,
      { type: "poll_failed", suggestionId: "s2", error: "e" },
      tracking,
    ],
    [tracking, { type: "accepted" }, { kind: "applied" }],
    [askIdle, { type: "accepted" }, askIdle],
    [tracking, { type: "discarded" }, askIdle],
    [askIdle, { type: "discarded" }, askIdle],
    [{ kind: "failed", error: "e", started: null }, { type: "typed" }, askIdle],
    [tracking, { type: "typed" }, tracking],
  ])("moves from %j on %j", (phase, event, next) => {
    expect(reduceAsk(phase, event)).toEqual(next)
  })

  it.each<[AskPhase, "queued" | "succeeded" | undefined, boolean]>([
    [creating, undefined, true],
    [tracking, "queued", true],
    [tracking, "succeeded", false],
    [askIdle, undefined, false],
  ])("is busy in %j while %s", (phase, status, busy) => {
    expect(suggestBusy(phase, status)).toBe(busy)
  })
})
