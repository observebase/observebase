import { describe, expect, it } from "vitest"

import { ApiError } from "@/api/errors"
import type { PanelDataResponse } from "@/dashboards/queries"
import type { LintResult } from "@/query-editor/server-lint"

import { metricsPanelFor } from "./panel"
import { failureHint, syntaxProblem, truncationNote } from "./problems"
import { summaryText } from "./results-section"
import { modeOf, searchAfter, validateMetricsSearch } from "./search"

describe("metricsPanelFor", () => {
  const slot = {
    id: "p1",
    title: "Requests",
    datasource: "prom",
    query: "up",
    y: 12,
  }

  it("adds a full-width instant table for the table view", () => {
    expect(metricsPanelFor({ ...slot, mode: "table" })).toEqual({
      id: "p1",
      title: "Requests",
      datasource: "prom",
      gridPos: { x: 0, y: 12, w: 24, h: 10 },
      type: "table",
      queries: [{ query: "up", instant: true, format: "table" }],
    })
  })

  it("adds a full-width time series with a table legend for the graph view", () => {
    expect(metricsPanelFor({ ...slot, mode: "graph" })).toEqual({
      id: "p1",
      title: "Requests",
      datasource: "prom",
      gridPos: { x: 0, y: 12, w: 24, h: 10 },
      type: "timeseries",
      queries: [{ query: "up" }],
      display: {
        legend: "bottom",
        legendMode: "table",
        legendValues: ["mean", "max", "last"],
      },
    })
  })
})

describe("syntaxProblem", () => {
  const text = "sum(rate(x[5m])\n  by (job"
  const lint = (
    patch: Partial<Extract<LintResult, { status: "ok" }>> = {}
  ): LintResult => ({
    status: "ok",
    query: text,
    items: [
      { severity: "warning", message: "slow", from: 0 },
      { severity: "error", message: "unclosed parenthesis", from: 21 },
    ],
    ...patch,
  })

  it("points a caret at the first error's line and column", () => {
    expect(syntaxProblem(lint(), text)).toEqual({
      message: "unclosed parenthesis",
      line: 2,
      column: 6,
      source: "  by (job",
      caret: "     ^",
    })
  })

  it.each<[string, LintResult | null]>([
    ["no lint yet", null],
    ["lint of another text", lint({ query: "up" })],
    [
      "only warnings",
      lint({ items: [{ severity: "warning", message: "w", from: 0 }] }),
    ],
    [
      "lint unavailable",
      { status: "unavailable", query: text, message: "down" },
    ],
  ])("reports nothing for %s", (_name, result) => {
    expect(syntaxProblem(result, text)).toBeNull()
  })
})

describe("failureHint", () => {
  it.each([
    [
      new ApiError(422, "limit_exceeded", "too many"),
      /more than the server allows/,
    ],
    [new ApiError(504, "query_timeout", "slow"), /took too long/],
  ])("explains %s", (error, hint) => {
    expect(failureHint(error)).toMatch(hint)
  })

  it.each([new ApiError(500, "internal", "boom"), new Error("boom"), "boom"])(
    "has no hint for %s",
    (error) => {
      expect(failureHint(error)).toBeNull()
    }
  )
})

describe("truncationNote", () => {
  it("names the row limit only when the table was cut", () => {
    expect(truncationNote(true)).toMatch(/row limit/)
    expect(truncationNote(false)).toBeNull()
  })
})

describe("summaryText", () => {
  function data(rows: number, frames: number, step: number, elapsed?: number) {
    return {
      frames: Array.from({ length: frames }, (_, index) => ({
        ref: String(index),
        fields: [],
      })),
      meta: {
        rows,
        step_ms: step,
        ...(elapsed === undefined ? {} : { elapsed_ms: elapsed }),
      },
    } as unknown as PanelDataResponse
  }

  it.each([
    [data(1, 0, 0), "table", "1 row"],
    [data(1200, 0, 0, 250), "table", "1,200 rows in 0.3 s"],
    [data(0, 3, 60_000), "graph", "3 series, step 1 m"],
    [data(0, 1, 15_000, 1500), "graph", "1 series, step 15 s in 1.5 s"],
    [data(0, 2, 0), "graph", "2 series"],
    [data(0, 13, 6000, 12), "graph", "13 series, step 6 s in under 0.1 s"],
    [data(3, 0, 0, 60), "table", "3 rows in 0.1 s"],
  ] as const)("summarises %# as %s", (response, mode, text) => {
    expect(summaryText(response, mode)).toBe(text)
  })
})

describe("metrics search", () => {
  it("keeps valid parameters and drops the rest", () => {
    expect(
      validateMetricsSearch({
        q: "up",
        ask: "how many",
        from: "now-6h",
        to: "now",
        mode: "table",
        ds: "prom",
        saved: 12,
      })
    ).toMatchObject({
      q: "up",
      ask: "how many",
      from: "now-6h",
      to: "now",
      mode: "table",
    })
    expect(validateMetricsSearch({ mode: "graph", ds: "prom" })).toEqual(
      expect.objectContaining({ mode: undefined })
    )
    expect(validateMetricsSearch({})).not.toHaveProperty("ds")
  })

  it("reads the view from the mode parameter", () => {
    expect(modeOf({ mode: "table" })).toBe("table")
    expect(modeOf({})).toBe("graph")
  })

  it("merges the next parameters over the current ones", () => {
    expect(searchAfter({ q: "up", from: "now-1h" }, { q: "down" })).toEqual({
      q: "down",
      from: "now-1h",
    })
  })
})
