import { describe, expect, it, vi } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import type { PanelDataMeta, WireFrame } from "@/dashboards/queries"
import type { DatasourceStatus } from "@/datasources/queries"
import type { Span } from "@/panels/traces/trace-model"
import { fixture, type Partially } from "@/test/api-fixtures"

import { traceSearchFromAnswer } from "./ask-answer"
import {
  attributeKey,
  compareBody,
  compareNote,
  compareRows,
  percentText,
  shareText,
  type TraceCompare,
} from "./compare"
import { liveRefreshMs } from "./live-refresh"
import {
  isWholeTrace,
  minimapRows,
  zoomedOffset,
  zoomFromDrag,
} from "./minimap"
import {
  durationScale,
  durationTicks,
  fittedWindow,
  nudgeSelection,
  scatterPoints,
  selectedRows,
  selectionFromDrag,
  selectionText,
  windowTicks,
  type Selection,
} from "./scatter"
import {
  askAfterSubmit,
  changesQuery,
  linkWithoutPage,
  normaliseTraceId,
  rangeInFuture,
  traceViewDatasource,
  traceViewRange,
  validateTraceSearch,
  validateTraceViewSearch,
} from "./search"
import {
  attributeFilter,
  clickhouseLatestTraceSpans,
  clickhouseTraceSearch,
  durationField,
  jaegerSearchFor,
  keepSelectionSearch,
  minExceedsMax,
  parseDuration,
  traceForm,
  traceQLAttribute,
  traceQLFor,
  traceSearchParams,
  traceSearchParamsWithCursor,
  traceStatsFilter,
  withDurationBounds,
} from "./search-query"
import { traceFilterChips } from "./trace-filters"
import {
  logsBodyHeight,
  logsDatasourceFor,
  opensLogsPage,
  previewTime,
  traceLogLines,
  traceLogsSearch,
  traceLogsWindow,
  withDeadline,
} from "./trace-logs"
import { nextTraceOrigin, traceOriginOf } from "./trace-origin"
import {
  placedPanel,
  traceByIdQuery,
  tracePanelQuery,
  tracePanelTitle,
  tracesPanelFor,
  traceSqlPanelFor,
} from "./trace-panel"
import {
  criticalPathDisabledText,
  traceNotes,
  traceNotice,
} from "./trace-query"
import { shorterRange, traceQLProblem } from "./trace-query-problem"
import {
  countText,
  decodeSort,
  encodeSort,
  hasErrorCounts,
  hasSpanCounts,
  listOrder,
  nextSort,
  openTraceLabel,
  pageSortParam,
  percentile,
  rowDurationText,
  sortTraceRows,
  traceRows,
  type TraceRow,
} from "./trace-rows"
import {
  frameRows,
  readableCell,
  traceIdField,
  traceIdOf,
  traceSqlParams,
  traceSqlSearch,
  traceSqlStart,
} from "./trace-sql"
import {
  histogramPercentile,
  noTracesText,
  p95Label,
  partialNote,
  partialReason,
} from "./trace-stats"
import { must } from "@/panels/must"

const traceA = "0af7651916cd43dd8448eb211c80319c"

function frame(
  fields: Record<
    string,
    { type?: "time" | "number" | "string"; values: unknown[] }
  >
): WireFrame {
  return {
    ref: "A",
    fields: Object.entries(fields).map(
      ([name, { type = "string", values }]) => ({ name, type, values })
    ),
  }
}

function row(patch: Partial<TraceRow>): TraceRow {
  return {
    traceId: traceA,
    start: 0,
    service: "api",
    span: "GET /",
    durationMs: 10,
    spans: 3,
    errors: 0,
    ...patch,
  }
}

function meta(patch: Partially<PanelDataMeta>): PanelDataMeta {
  return fixture(componentSchemas.DataMeta, {
    truncated: false,
    partial: false,
    rows: 10,
    ...patch,
  })
}

describe("trace search addresses", () => {
  it("keeps only valid values", () => {
    expect(
      validateTraceSearch({
        service: "api",
        span: "x\u0007",
        min: "10ms",
        max: "soon",
        errors: "1",
        page: "1",
        sort: "-spans",
        page_size: "25",
      })
    ).toMatchObject({
      service: "api",
      span: undefined,
      min: "10ms",
      max: undefined,
      errors: "1",
      page: undefined,
      sort: "-spans",
    })
    expect(validateTraceSearch({ sort: "-duration" }).sort).toBeUndefined()
    expect(validateTraceSearch({ page_size: "100" }).page_size).toBe(100)
    expect(validateTraceSearch({ size: "100" })).not.toHaveProperty("size")
    expect(
      validateTraceSearch({ sort: "weird", service: "s".repeat(201) })
    ).toMatchObject({ sort: undefined, service: undefined })
    expect(
      validateTraceViewSearch({ span: "ABCDEF0123456789", ds: "tempo" })
    ).toMatchObject({ span: "abcdef0123456789", ds: "tempo" })
    expect(validateTraceViewSearch({ span: "short" }).span).toBeUndefined()
  })

  it.each([
    [traceA.toUpperCase(), traceA],
    ["8448eb211c80319c", "8448eb211c80319c"],
    ["xyz", null],
  ])("normalises the trace id %s", (input, id) => {
    expect(normaliseTraceId(input)).toBe(id)
  })

  it("keeps the question only while the filters stay the same", () => {
    const search = { service: "api", ask: "slow?" }
    expect(askAfterSubmit(search, { service: "api" })).toBe("slow?")
    expect(askAfterSubmit(search, { service: "web" })).toBeUndefined()
    expect(changesQuery({ page: 2 })).toBe(false)
    expect(changesQuery({ q: "{}" })).toBe(true)
  })

  it("resolves the view's source and range", () => {
    const sources = [{ uid: "a" }, { uid: "b" }]
    expect(traceViewDatasource(sources, "b")).toEqual({ uid: "b" })
    expect(traceViewDatasource(sources, undefined)).toBeUndefined()
    expect(traceViewDatasource([{ uid: "a" }], undefined)).toEqual({ uid: "a" })
    expect(traceViewRange({})).toEqual({ from: "now-24h", to: "now" })
    expect(rangeInFuture({ from: "now+1h", to: "now+2h" }, Date.now())).toBe(
      true
    )
    expect(linkWithoutPage("https://x.test/traces/t?page=3&q=1")).toBe(
      "https://x.test/traces/t?q=1"
    )
  })
})

describe("trace queries", () => {
  it.each([
    ["250ms", 250e6],
    ["1.5s", 1.5e9],
    ["2m", 120e9],
    ["3µs", 3000],
    ["10", null],
  ])("parses the duration %s", (text, ns) => {
    expect(parseDuration(text)).toBe(ns)
  })

  it.each([
    ["2s", "250ms", true],
    ["250ms", "2s", false],
    ["1s", "1000ms", false],
    ["", "1s", false],
    ["2s", "", false],
    ["2s", "x", false],
  ])("compares the bounds %s and %s", (min, max, exceeds) => {
    expect(minExceedsMax(min, max)).toBe(exceeds)
  })

  it.each([
    [12.34, "down", "12.3ms"],
    [12.34, "up", "12.4ms"],
    [2500, "up", "2.5s"],
  ] as const)("writes %s ms rounded %s as %s", (ms, round, text) => {
    expect(durationField(ms, round)).toBe(text)
  })

  const form = {
    service: 'my "api"',
    span: "GET /",
    min: "5µs",
    max: "1s",
    errors: true,
  }

  it("writes the form as TraceQL, a Jaeger search and ClickHouse SQL", () => {
    expect(traceQLFor(form)).toBe(
      '{resource.service.name = "my \\"api\\"" && name = "GET /" && duration >= 5us && duration <= 1s && status = error}'
    )
    expect(jaegerSearchFor(form)).toBe(
      'service="my \\"api\\"" operation="GET /" minDuration=5us maxDuration=1s error=true'
    )
    expect(jaegerSearchFor(traceForm({}))).toBe("minDuration=0s")
    expect(clickhouseTraceSearch(form)).toContain(
      "otel_traces.ServiceName = 'my \"api\"'"
    )
    expect(clickhouseTraceSearch(form)).toContain(
      "otel_traces.Duration >= 5000 AND otel_traces.Duration <= 1000000000"
    )
    expect(clickhouseTraceSearch(traceForm({}))).not.toContain("Matching")
    expect(clickhouseLatestTraceSpans(traceForm({ errors: "1" }))).toContain(
      "lower(StatusCode) IN"
    )
  })

  it.each([
    [
      "span",
      "http.status",
      "500",
      false,
      '{ (span.http.status = 500 || span.http.status = "500") }',
    ],
    ["resource", "odd key", "true", true, '{ resource."odd key" != true }'],
    ["span", "id", "-1", true, '{ (span.id != -1 && span.id != "-1") }'],
  ] as const)(
    "writes a %s attribute condition for %s",
    (scope, key, value, negate, text) => {
      expect(traceQLAttribute(scope, key, value, negate)).toBe(text)
    }
  )

  it.each([
    ["tempo", {}, "name", "GET", { q: '{name = "GET"}' }],
    [
      "tempo",
      { q: "{ status = error }" },
      "kind",
      "SERVER",
      { q: "{ status = error && kind = server }" },
    ],
    [
      "tempo",
      { q: "{}" },
      "span.http.route",
      "/a",
      { q: '{span.http.route = "/a"}' },
    ],
    ["tempo", {}, "event.name", "x", null],
    ["tempo", { q: "no braces" }, "name", "x", null],
    ["jaeger", {}, "name", "GET", { span: "GET" }],
    [
      "jaeger",
      { q: "service=a operation=old" },
      "name",
      "new op",
      { q: 'service=a operation="new op"' },
    ],
    [
      "jaeger",
      { q: "minDuration=0s" },
      "resource.service.name",
      "web",
      { q: "service=web" },
    ],
    ["clickhouse", {}, "resource.service.name", "web", { service: "web" }],
    ["clickhouse", {}, "span.x", "1", null],
  ] as const)(
    "filters a %s search %j on %s",
    (type, search, attribute, value, result) => {
      expect(attributeFilter(type, search, attribute, value)).toEqual(result)
    }
  )

  it("narrows the search to a selection, keeping tighter bounds", () => {
    const selection: Selection = {
      from: 0,
      to: 60_000,
      minMs: 100,
      maxMs: 2000,
    }
    expect(
      keepSelectionSearch("tempo", { q: "{ }", min: "200ms" }, selection)
    ).toEqual({
      from: "1970-01-01T00:00:00.000Z",
      to: "1970-01-01T00:01:00.000Z",
      min: "200ms",
      max: "2s",
      q: "{duration >= 100ms && duration <= 2s}",
    })
    expect(
      keepSelectionSearch(
        "jaeger",
        { q: "service=a minDuration=300ms" },
        { ...selection, maxMs: null }
      )
    ).toMatchObject({
      q: "service=a minDuration=300ms",
      max: undefined,
    })
    expect(keepSelectionSearch("tempo", { q: "bad" }, selection)).toBeNull()
    expect(withDurationBounds("{ a }", "1ms", undefined)).toBe(
      "{ a && duration >= 1ms }"
    )
  })

  it("builds the search request for each type", () => {
    expect(
      traceSearchParams("tempo", { service: "api", page: 2 })
    ).toMatchObject({
      query: '{resource.service.name = "api"}',
      page: 2,
      kind: "instant",
    })
    expect(traceSearchParams("clickhouse", { sort: "spans" })).toMatchObject({
      sort: "Spans",
    })
    expect(
      traceSearchParams("clickhouse", { sort: "none" })
    ).not.toHaveProperty("sort")
    expect(
      traceSearchParamsWithCursor({ query: "q" } as never, "c1")
    ).toMatchObject({ cursor: "c1" })
    expect(traceStatsFilter("tempo", { q: "{x}" })).toBe("{x}")
    expect(traceStatsFilter("clickhouse", { service: "api" })).toBe(
      "ServiceName = 'api'"
    )
  })

  it("explains TraceQL problems and Tempo's search limit", () => {
    expect(
      traceQLProblem(
        "parse error at line 1, col 7: syntax error: unexpected $end",
        "{ a = }"
      )
    ).toBe(
      'Invalid TraceQL at line 1, column 7 after "{ a =": unexpected end of the query.'
    )
    expect(traceQLProblem("parse error at line 1, col 1: bad", "x")).toBe(
      "Invalid TraceQL at line 1, column 1: bad."
    )
    expect(
      traceQLProblem(`parse error at line 1, col 40: bad`, "x".repeat(50))
    ).toContain('after "...')
    expect(traceQLProblem("invalid query: Invalid TraceQL at line 2", "")).toBe(
      "Invalid TraceQL at line 2"
    )
    expect(
      traceQLProblem("invalid query: invalid TraceQL query: odd", "")
    ).toBe("invalid TraceQL query: odd")
    expect(shorterRange("Tempo searches at most 7 days at a time")).toEqual({
      from: "now-7d",
      label: "Last 7 days",
    })
    expect(shorterRange("Tempo searches at most 1 minute at a time")).toEqual({
      from: "now-1m",
      label: "Last 1 minute",
    })
    expect(shorterRange("other")).toBeNull()
  })

  it("reads filters from an agent's answer", () => {
    expect(
      traceSearchFromAnswer(
        {
          query: " {} ",
          traceFilters: {
            service: " api ",
            span: "",
            min: "fast",
            max: "2s",
            errors: true,
          },
        },
        "tempo"
      )
    ).toEqual({
      service: "api",
      span: undefined,
      min: undefined,
      max: "2s",
      errors: "1",
      q: "{}",
    })
    expect(
      traceSearchFromAnswer(
        { query: "SELECT 1", traceFilters: null },
        "clickhouse"
      ).q
    ).toBeUndefined()
  })

  it("shows each filter as a chip", () => {
    expect(
      traceFilterChips("jaeger", { service: "api", errors: "1", q: "x" })
    ).toEqual([
      { key: "service", label: "Service", value: "api" },
      { key: "errors", label: "Errors only", value: "" },
      { key: "q", label: "Search", value: "x" },
    ])
    expect(traceFilterChips("tempo", { q: "{}" })[0]?.label).toBe("TraceQL")
  })

  it("refreshes live only on a relative range", () => {
    expect(liveRefreshMs(true, { from: "now-15m", to: "now" })).toBe(10_000)
    expect(liveRefreshMs(true, { from: "now/d", to: "1700000000000" })).toBe(
      false
    )
    expect(liveRefreshMs(false, { from: "now-15m", to: "now" })).toBe(false)
  })
})

describe("trace rows", () => {
  it("reads rows from frames, marking traces whose root has not arrived", () => {
    const rows = traceRows([
      frame({ other: { values: [1] } }),
      frame({
        traceid: { values: [traceA, "", "b"] },
        StartTime: { type: "number", values: [1000, 2000, "3000"] },
        ServiceName: { values: ["api", "x", "<root span not yet received>"] },
        SpanName: { values: ["GET /", "x", ""] },
        Duration: { type: "number", values: [2_000_000, 1, "5"] },
        Spans: { type: "number", values: [4, 1, " "] },
        Errors: { type: "number", values: [1, 0, Number.NaN] },
      }),
    ])
    expect(rows).toEqual([
      {
        traceId: traceA,
        start: 1000,
        service: "api",
        span: "GET /",
        durationMs: 2,
        spans: 4,
        errors: 1,
        matching: null,
      },
      {
        traceId: "b",
        start: 3000,
        service: "<root span not yet received>",
        span: "",
        durationMs: null,
        incomplete: true,
        spans: null,
        errors: null,
        matching: null,
      },
    ])
    expect(hasErrorCounts(rows)).toBe(false)
    expect(hasSpanCounts(rows.slice(0, 1))).toBe(true)
    expect(hasErrorCounts([])).toBe(false)
  })

  it("labels rows and counts", () => {
    expect(countText(1, "trace")).toBe("1 trace")
    expect(countText(1200, "span")).toBe("1,200 spans")
    expect(rowDurationText(row({ incomplete: true }))).toBe("Incomplete")
    expect(rowDurationText(row({ durationMs: null }))).toBe("-")
    expect(openTraceLabel(row({ durationMs: 1500 }))).toBe(
      "Open trace 0af76519, GET /, 1.50 seconds"
    )
    expect(
      openTraceLabel(row({ span: "", durationMs: null, incomplete: true }))
    ).toBe("Open trace 0af76519, incomplete trace")
  })

  it("sorts with missing values last", () => {
    const rows = [
      row({ traceId: "a", service: "b", durationMs: 5 }),
      row({ traceId: "b", service: "", durationMs: null }),
      row({ traceId: "c", service: "a", durationMs: 9 }),
    ]
    expect(
      sortTraceRows(rows, { key: "duration", direction: "descending" }).map(
        (r) => r.traceId
      )
    ).toEqual(["c", "a", "b"])
    expect(
      sortTraceRows(rows, { key: "service", direction: "ascending" }).map(
        (r) => r.traceId
      )
    ).toEqual(["c", "a", "b"])
    expect(sortTraceRows(rows, null)).toEqual(rows)
  })

  it.each([
    [
      undefined,
      { key: "duration", direction: "descending" },
      undefined,
      "-Duration",
    ],
    ["none", null, "none", undefined],
    ["start", { key: "start", direction: "ascending" }, "start", "StartTime"],
    [
      "-errors",
      { key: "errors", direction: "descending" },
      "-errors",
      "-Errors",
    ],
    [
      "bogus",
      { key: "duration", direction: "descending" },
      undefined,
      "-Duration",
    ],
  ] as const)("decodes the sort %s", (text, sort, encoded, param) => {
    expect(decodeSort(text)).toEqual(sort)
    expect(encodeSort(sort)).toBe(encoded)
    expect(pageSortParam(sort)).toBe(param)
  })

  it("cycles a column's sort through both directions and off", () => {
    const first = nextSort(null, "spans")
    expect(first).toEqual({ key: "spans", direction: "ascending" })
    const second = nextSort(first, "spans")
    expect(second).toEqual({ key: "spans", direction: "descending" })
    expect(nextSort(second, "spans")).toBeNull()
    expect(nextSort(null, "duration")).toEqual({
      key: "duration",
      direction: "descending",
    })
  })

  it("words the list order", () => {
    expect(listOrder(null)).toEqual({ text: "newest first", newest: true })
    expect(listOrder({ key: "duration", direction: "ascending" })).toEqual({
      text: "fastest first",
      newest: false,
    })
  })

  it("takes percentiles by rank", () => {
    expect(percentile([], 95)).toBeNull()
    expect(percentile([5, 1, 3, 2, 4], 50)).toBe(3)
    expect(percentile([5, 1], 0)).toBe(1)
  })
})

describe("duration scatter", () => {
  it("scales durations by decade and picks a few ticks", () => {
    const scale = durationScale(450)
    expect(scale.maxMs).toBe(1000)
    expect(scale.y(1000)).toBe(1)
    expect(scale.y(0)).toBe(0)
    expect(scale.ms(1 / 3)).toBeCloseTo(10)
    expect(durationTicks(450)).toEqual([10, 100, 1000])
    expect(durationTicks(86_400_000)).toEqual([1000, 600_000, 86_400_000])
  })

  it("places rows with a start and a duration", () => {
    const rows = [
      row({ start: 50, durationMs: 100, errors: 2 }),
      row({ start: null }),
      row({ durationMs: null }),
    ]
    expect(scatterPoints(rows, { start: 0, end: 100 }, 1000)).toEqual([
      { traceId: traceA, x: 0.5, y: 0.5, error: true },
    ])
    expect(
      scatterPoints(rows.slice(0, 1), { start: 0, end: 0 }, 1000)[0]?.x
    ).toBe(0)
  })

  it("fits a padded window around the rows", () => {
    expect(fittedWindow([row({ start: null })])).toBeNull()
    expect(fittedWindow([row({ start: 10_000 })])).toEqual({
      start: 9500,
      end: 10_500,
    })
    expect(fittedWindow([row({ start: 0 }), row({ start: 100_000 })])).toEqual({
      start: -5000,
      end: 105_000,
    })
  })

  it("ticks the time axis on round steps", () => {
    const start = Date.UTC(2026, 0, 1)
    expect(windowTicks({ start, end: start }, 5)).toEqual([])
    const ticks = windowTicks({ start, end: start + 60_000 }, 6)
    expect(ticks.length).toBeGreaterThan(1)
    expect(must(ticks[1]) - must(ticks[0])).toBe(10_000)
  })

  it("turns a drag into a selection, ignoring clicks", () => {
    const scale = durationScale(450)
    const range = { start: 0, end: 1000 }
    const plot = { width: 100, height: 300 }
    expect(
      selectionFromDrag({ x: 10, y: 10 }, { x: 12, y: 100 }, plot, range, scale)
    ).toBeNull()
    expect(
      selectionFromDrag(
        { x: 0, y: 0 },
        { x: 10, y: 10 },
        { width: 0, height: 0 },
        range,
        scale
      )
    ).toBeNull()
    const selection = selectionFromDrag(
      { x: 50, y: 300 },
      { x: 10, y: 1 },
      plot,
      range,
      scale
    )
    expect(selection).toMatchObject({ from: 100, to: 500, maxMs: null })
    expect(selection?.minMs).toBeCloseTo(1)
    expect(
      selectionFromDrag(
        { x: 10, y: 100 },
        { x: 50, y: 200 },
        plot,
        range,
        scale
      )?.maxMs
    ).toBeCloseTo(100)
  })

  it("selects rows inside and nudges each handle within bounds", () => {
    const selection: Selection = { from: 100, to: 500, minMs: 10, maxMs: 100 }
    expect(
      selectedRows(
        [
          row({ start: 200, durationMs: 50 }),
          row({ start: 200, durationMs: 500 }),
          row({ start: 600 }),
        ],
        selection
      )
    ).toHaveLength(1)
    const range = { start: 0, end: 600 }
    const scale = durationScale(1000)
    expect(nudgeSelection(selection, "start", -200, range, scale).from).toBe(0)
    expect(nudgeSelection(selection, "end", 1, range, scale).to).toBe(510)
    expect(nudgeSelection(selection, "end", -100, range, scale).to).toBe(100)
    expect(
      nudgeSelection(selection, "floor", 10, range, scale).minMs
    ).toBeCloseTo(100)
    expect(nudgeSelection(selection, "floor", -100, range, scale).minMs).toBe(1)
  })

  it("describes a selection", () => {
    expect(
      selectionText({ from: 0, to: 1000, minMs: 10, maxMs: null }, 2, "UTC")
    ).toMatch(/^2 traces selected: .+ to .+, slower than 10 ms$/)
    expect(
      selectionText({ from: 0, to: 1000, minMs: 10, maxMs: 20 }, 1, "UTC")
    ).toMatch(/^1 trace selected: .+, between 10 ms and 20 ms$/)
  })
})

describe("comparing selected traces", () => {
  const result = (patch: Partially<TraceCompare>): TraceCompare =>
    fixture(componentSchemas.TraceCompare, {
      selected: { requested: 2, read: 2 },
      baseline: { requested: 3, read: 3 },
      attributes: 1200,
      partial: false,
      truncated: false,
      differences: [],
      ...patch,
    })

  it("sends the newest selected and other traces", () => {
    const selection: Selection = { from: 0, to: 100, minMs: 1, maxMs: null }
    expect(
      compareBody(
        [
          row({ traceId: "a", start: 10 }),
          row({ traceId: "b", start: 50 }),
          row({ traceId: "c", start: 500 }),
          row({ traceId: "d", start: null }),
        ],
        selection,
        { from: "f", to: "t" }
      )
    ).toEqual({
      selected: ["b", "a"],
      baseline: ["c", "d"],
      from: "f",
      to: "t",
    })
  })

  it("splits strong and weak differences and words the shares", () => {
    const strong = {
      attribute: "span.db",
      value: "x",
      selected_share: 0.9,
      baseline_share: 0.1,
      selected_count: 9,
      baseline_count: 1,
    }
    const weak = { ...strong, selected_share: 0.3, baseline_share: 0.2 }
    expect(compareRows(result({ differences: [strong, weak] }))).toEqual({
      strong: [strong],
      weak: [weak],
    })
    expect(percentText(0.456)).toBe("46%")
    expect(shareText(strong)).toBe(
      "90 percent of selected traces, 10 percent of the rest"
    )
    expect(attributeKey("resource.service.name")).toBe("service.name")
  })

  it("notes traces left unread at the time limit", () => {
    expect(compareNote(result({}))).toBeNull()
    expect(
      compareNote(
        result({
          partial: true,
          selected: { requested: 5, read: 3 },
          baseline: { requested: 4, read: 4 },
        })
      )
    ).toMatch(/2 traces were not read/)
  })
})

describe("trace stats and notes", () => {
  it("reads percentiles from a histogram", () => {
    const histogram = [
      { le_ms: 10, count: 90 },
      { le_ms: 100, count: 10 },
    ]
    expect(histogramPercentile([], 95)).toBeNull()
    expect(histogramPercentile(histogram, 50)).toBe(10)
    expect(histogramPercentile(histogram, 95)).toBe(100)
    expect(p95Label({})).toBe("p95 of all traces")
    expect(p95Label({ service: "api" })).toBe("p95 of all api traces")
  })

  it.each([
    [{ cut: true, rowCount: 5, hasNext: true }, /newest matches it found/],
    [{ cut: true, rowCount: 5, hasNext: false }, /may be missing/],
    [
      { cut: false, rowCount: 20, hasNext: true },
      /^This page shows 20 traces, slowest first; more matches/,
    ],
    [
      { cut: false, rowCount: 1, hasNext: false },
      /^This page shows 1 trace, slowest first; the rest are on the earlier pages/,
    ],
  ])("explains a partial page %j", (patch, text) => {
    expect(
      partialReason({ order: "slowest first", pageSize: 20, ...patch })
    ).toMatch(text)
  })

  it("explains an empty or cut search", () => {
    expect(noTracesText(false, "in the last hour")).toBe(
      "No traces match in the last hour."
    )
    expect(noTracesText(false, "yesterday")).toBe("No traces match yesterday.")
    expect(noTracesText(false, "so far today")).toBe(
      "No traces match so far today."
    )
    expect(noTracesText(true, "in the last hour")).toMatch(
      /^Tempo stopped searching/
    )
    expect(partialNote([row({ start: null })], "UTC")).toBeNull()
    expect(
      partialNote([row({ start: 0 }), row({ start: 60_000 })], "UTC")
    ).toMatchObject({
      from: "1970-01-01T00:00:00.000Z",
      to: "1970-01-01T00:01:00.000Z",
      text: expect.stringMatching(/^The 2 found cover /) as string,
    })
  })

  it("notes a cut, partial or folded trace", () => {
    expect(traceNotes(meta({ partial: true }))).toHaveLength(1)
    expect(traceNotes(meta({}))).toEqual([])
    expect(
      criticalPathDisabledText(
        meta({ truncated: true, rows: 1000, rows_total: 5000 })
      )
    ).toBe("Critical path needs all spans. This trace is cut at 1,000.")
    expect(criticalPathDisabledText(meta({ truncated: true }))).toBeUndefined()
    expect(
      traceNotice(
        meta({
          truncated: true,
          rows: 1000,
          rows_total: 5000,
          bytes: 2_000_000,
        }),
        1000,
        false
      )
    ).toBe(
      "This trace has 5,000 spans. The first 1,000 (about 2 MB) by start time are loaded; the rest are not."
    )
    expect(traceNotice(meta({}), 12_000, true)).toMatch(
      /^This trace has 12,000 spans\. Repeated spans are folded/
    )
    expect(traceNotice(meta({}), 10, false)).toBeNull()
  })
})

describe("trace panels and SQL", () => {
  it("builds panels for dashboards", () => {
    expect(
      tracesPanelFor({
        id: "p",
        title: "T",
        datasource: "ch",
        type: "clickhouse",
        query: "SELECT",
        y: 4,
      })
    ).toMatchObject({
      type: "traces",
      gridPos: { x: 0, y: 4, w: 24, h: 12 },
      queries: [{ query: "SELECT", format: "table" }],
    })
    expect(
      tracesPanelFor({
        id: "p",
        title: "T",
        datasource: "t",
        type: "tempo",
        query: "{}",
        y: 0,
      }).queries
    ).toEqual([{ query: "{}" }])
    const sql = traceSqlPanelFor({
      id: "p",
      title: "T",
      datasource: "ch",
      query: "SELECT",
      y: 2,
    })
    expect(sql).toMatchObject({ type: "table", gridPos: { h: 10 } })
    expect(placedPanel(sql, { id: "q", title: "U", y: 9 })).toMatchObject({
      id: "q",
      title: "U",
      gridPos: { y: 9, h: 10 },
    })
    expect(tracePanelQuery("tempo", { q: "{a}" })).toBe("{a}")
    expect(tracePanelQuery("clickhouse", {})).toMatch(
      /^SELECT TraceId AS traceID/
    )
    expect(traceByIdQuery("jaeger", traceA)).toBe(traceA)
    expect(traceByIdQuery("clickhouse", traceA)).toContain(
      `TraceId = '${traceA}'`
    )
    expect(tracePanelTitle({})).toBe("Traces")
    expect(tracePanelTitle({ service: "api", span: "GET" })).toBe(
      "Traces: api GET"
    )
  })

  it("reads trace ids and readable cells from SQL results", () => {
    expect(readableCell("Timestamp", "time", 0)).toMatchObject({ raw: "0 ms" })
    expect(readableCell("Duration", "number", 2_000_000)).toEqual({
      text: "2 ms",
      raw: "2000000 ns",
    })
    expect(readableCell("Spans", "number", 3)).toBeNull()
    expect(readableCell("Duration", "number", "x")).toBeNull()
    expect(traceIdField(frame({ trace_id: { values: [] } }))).toBe("trace_id")
    expect(traceIdOf(traceA.toUpperCase())).toBe(traceA)
    expect(traceIdOf(3)).toBeNull()
    expect(frameRows(undefined)).toBe(0)
    expect(
      frameRows(frame({ a: { values: [1, 2] }, b: { values: [1] } }))
    ).toBe(2)
  })

  it("starts SQL from the form and clears the form when SQL runs", () => {
    expect(traceSqlStart({ q: "SELECT 1" })).toBe("SELECT 1")
    expect(traceSqlStart({})).toMatch(/^SELECT TraceId/)
    expect(traceSqlSearch("SELECT 2")).toEqual({
      q: "SELECT 2",
      service: undefined,
      span: undefined,
      min: undefined,
      max: undefined,
      errors: undefined,
      sort: undefined,
      ask: undefined,
    })
    expect(traceSqlParams("SELECT 2", { page: 3 })).toMatchObject({
      query: "SELECT 2",
      page: 3,
      asWritten: true,
    })
  })
})

describe("logs of a trace", () => {
  function source(uid: string, type: string): DatasourceStatus {
    return fixture(componentSchemas.DatasourceStatus, {
      uid,
      type,
      name: uid,
      source: "file",
      healthy: true,
      health_state: "healthy",
    })
  }

  it("picks the remembered, then the same family, then the first logs source", () => {
    const loki = source("loki", "loki")
    const ch = source("ch", "clickhouse")
    const es = source("es", "elasticsearch")
    const all = [
      es,
      loki,
      ch,
      source("observebase-audit", "opensearch"),
      source("tempo", "tempo"),
    ]
    expect(logsDatasourceFor("tempo", [source("tempo", "tempo")])).toBeNull()
    expect(logsDatasourceFor("tempo", [loki])).toBe(loki)
    expect(logsDatasourceFor("ch", all)).toBe(ch)
    expect(logsDatasourceFor("tempo", all)).toBe(loki)
    expect(logsDatasourceFor("tempo", [es, ch])).toBe(es)
    localStorage.setItem("observebase-trace-logs-datasource", "es")
    expect(logsDatasourceFor("ch", all)).toBe(es)
    localStorage.clear()
  })

  it("searches logs a minute around the trace", () => {
    expect(traceLogsWindow(1000.5, 10)).toEqual({ from: "-59000", to: "61011" })
    expect(
      traceLogsSearch(
        "loki",
        traceA,
        { from: "1", to: "2" },
        "8448eb211c80319c"
      ).q
    ).toBe(
      `{service_name=~".+"} | trace_id="${traceA}" | span_id="8448eb211c80319c"`
    )
    expect(
      traceLogsSearch("clickhouse", traceA, { from: "1", to: "2" }).q
    ).toContain(`WHERE $__timeFilter(Timestamp) AND TraceId = '${traceA}'`)
    expect(
      traceLogsSearch("clickhouse", traceA, { from: "1", to: "2" }).q
    ).not.toMatch(/ORDER BY|LIMIT/i)
    expect(
      traceLogsSearch("clickhouse", traceA, { from: "1", to: "2" }, "s").q
    ).toContain("SpanId = 's'")
  })

  it("reads log lines in time order", () => {
    expect(
      traceLogLines([
        frame({
          ts: { type: "time", values: [20, 10] },
          Message: { values: ["second", "first"] },
        }),
        frame({
          ts: { type: "time", values: [null] },
          detail: { values: ["untimed"] },
        }),
      ])
    ).toEqual([
      { time: null, body: "untimed" },
      { time: 10, body: "first" },
      { time: 20, body: "second" },
    ])
  })

  it("words counts, times and sizes", () => {
    expect(previewTime(null)).toBe("-")
    expect(previewTime(Date.UTC(2026, 0, 1, 0, 0, 7, 45))).toBe("07.045")
    expect(opensLogsPage("loki")).toBe(true)
    expect(opensLogsPage("elasticsearch")).toBe(false)
    expect(logsBodyHeight(100)).toBe(320)
    expect(logsBodyHeight(400)).toBe(400)
  })

  it("turns a request past its deadline into a timeout the reader can act on", async () => {
    vi.useFakeTimers()
    const never = (signal: AbortSignal) =>
      new Promise<never>((_, reject) =>
        signal.addEventListener("abort", () => reject(new Error("aborted")))
      )
    const pending = withDeadline(never, undefined, 100)
    const caught = pending.catch((error: unknown) => error)
    await vi.advanceTimersByTimeAsync(100)
    expect(await caught).toMatchObject({
      status: 504,
      code: "query_timeout",
      message: expect.stringMatching(/did not answer in time/) as string,
    })
    const caller = new AbortController()
    const cancelled = withDeadline(never, caller.signal, 100).catch(
      (error: unknown) => error
    )
    caller.abort()
    expect(await cancelled).toEqual(new Error("aborted"))
    expect(await withDeadline(() => Promise.resolve(5), undefined, 100)).toBe(5)
    vi.useRealTimers()
  })
})

describe("trace origin and minimap", () => {
  it("remembers where a trace was opened from", () => {
    const logs = { pathname: "/logs/loki", href: "/logs/loki?q=x" }
    expect(traceOriginOf(logs)).toEqual({
      label: "Back to logs",
      href: "/logs/loki?q=x",
    })
    expect(traceOriginOf({ pathname: "/", href: "/" })).toBeNull()
    const kept = { label: "Back to traces", href: "/traces/t" }
    expect(
      nextTraceOrigin(kept, logs, { pathname: "/t/abc", href: "" })
    ).toEqual({ label: "Back to logs", href: "/logs/loki?q=x" })
    expect(
      nextTraceOrigin(
        kept,
        { pathname: "/t/x", href: "" },
        { pathname: "/t/abc", href: "" }
      )
    ).toBe(kept)
    expect(nextTraceOrigin(kept, logs, { pathname: "/logs", href: "" })).toBe(
      kept
    )
    expect(
      nextTraceOrigin(kept, undefined, { pathname: "/t/a", href: "" })
    ).toBe(kept)
  })

  it("lays out the minimap and zooms by dragging", () => {
    const span = { offset: 0.25, width: 0.5, slot: 2, error: true } as Span
    expect(minimapRows([], 100)).toEqual([])
    expect(minimapRows([span, span], 100)).toEqual([
      { top: 0, left: 0.25, width: 0.5, slot: 2, error: true },
      { top: 50, left: 0.25, width: 0.5, slot: 2, error: true },
    ])
    expect(zoomFromDrag(10, 11, 100, { start: 0, end: 1 })).toBeNull()
    expect(zoomFromDrag(80, 20, 100, { start: 0, end: 0.5 })).toEqual({
      start: 0.1,
      end: 0.4,
    })
    expect(isWholeTrace({ start: 0, end: 1 })).toBe(true)
    expect(isWholeTrace({ start: 0.1, end: 1 })).toBe(false)
    expect(zoomedOffset(span, { start: 0.5, end: 1 })).toEqual({
      offset: 0,
      width: 0.5,
    })
    expect(zoomedOffset(span, { start: 0.8, end: 1 })).toBeNull()
    expect(zoomedOffset(span, { start: 0.5, end: 0.5 })).toBeNull()
  })
})
