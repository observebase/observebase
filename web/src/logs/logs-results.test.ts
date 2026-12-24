import { describe, expect, it } from "vitest"

import { ApiError } from "@/api/errors"
import { componentSchemas } from "@/api/schema.zod.gen"
import type { WireFrame } from "@/dashboards/queries"
import type { DatasourceStatus } from "@/datasources/queries"
import type { LogEntry } from "@/panels/logs/logs-model"
import { fixture, type Partially } from "@/test/api-fixtures"

import {
  bucketAt,
  bucketSpans,
  brushRange,
  moveEdge,
  selectionOf,
  walkBucket,
} from "./brush"
import {
  barPercent,
  basisNote,
  facetCountText,
  facetsErrorText,
  fieldRows,
  fieldsNote,
  filterQuery,
  kindBadge,
  kindTitle,
  splitFields,
  storedFacetsOpen,
  storeFacetsOpen,
  topValuesTitle,
  type FacetField,
  type LogFacets,
} from "./facets"
import {
  anchorFrames,
  anchorMatcher,
  anchorNs,
  contextFrames,
  contextQueryFor,
  moreLines,
  openingQuery,
} from "./context-query"
import {
  emptyTail,
  keysOf,
  mergeTail,
  newestTime,
  rowCount,
  startTail,
  timesWhere,
  withoutKeys,
} from "./frames"
import {
  columnList,
  columnsText,
  defaultColumns,
  fieldNames,
  lineId,
  linePermalink,
  moveColumn,
} from "./line-fields"
import {
  patternParts,
  patternRegex,
  patternsErrorText,
  patternsFooter,
  patternsHeading,
  shareText,
  smallPatterns,
  hasTrends,
  sampledTrends,
  sortPatterns,
  trendChange,
  withPatternFilter,
  type LogPattern,
  type LogPatterns,
} from "./patterns"
import { parseKql } from "./kql"
import {
  levelEmptyTitle,
  levelFilterText,
  newestLevelsLabel,
} from "./logs-results"
import { problemOf, unreadableKql } from "./query-problem"
import {
  parseTailEvent,
  tailFailureText,
  tailStartFrom,
  tailUrl,
} from "./tail-stream"
import {
  recentlyArrived,
  tailExpired,
  tailPaused,
  tailReceived,
  tailResumed,
  tailStarted,
  tailStatusText,
  tailVolume,
} from "./tail-state"
import {
  spanIdOf,
  traceDatasourceFor,
  traceIdOf,
  traceRangeAround,
} from "./trace-link"
import {
  bucketTotal,
  partialVolumeText,
  selectionText,
  uncountedBuckets,
  volumeBucketText,
  volumeCaption,
  volumeFailureText,
  volumeLabel,
  tickPlacement,
  volumeTotals,
  newestBucketWith,
  newestLevelsMove,
} from "./volume"
import { must } from "@/panels/must"

function lines(
  times: number[],
  bodies = times.map((time) => `line ${time}`)
): WireFrame {
  return {
    ref: "A",
    fields: [
      { name: "Time", type: "time", values: times },
      { name: "Line", type: "string", values: bodies },
    ],
  }
}

function entry(patch: Partial<LogEntry>): LogEntry {
  return {
    key: "k",
    time: 1000,
    level: null,
    message: "m",
    labels: {},
    repeats: 1,
    details: [],
    ...patch,
  }
}

describe("tail buffer", () => {
  it("keeps new lines once, drops lines older than the window and the oldest past the cap", () => {
    const started = startTail([lines([1, 2])], 50, 2)
    expect(rowCount(started.frames)).toBe(1)
    expect(started).toMatchObject({ received: 0, startedAt: 50, added: [] })
    const next = mergeTail(started, [lines([2, 3, 4])], 2)
    expect(rowCount(next.frames)).toBe(2)
    expect(newestTime(next.frames)).toBe(4)
    expect(next.received).toBe(2)
    expect(next.added).toHaveLength(2)
    expect(
      mergeTail(emptyTail, [lines([5, 5, 5], ["a", "b", "c"])], 2).frames[0]
        ?.fields[1]?.values
    ).toHaveLength(2)
    expect(newestTime([])).toBeNull()
  })

  it("finds and hides lines by key", () => {
    const frames = [lines([1, 2])]
    const keys = [...keysOf(frames)]
    expect(timesWhere(frames, (key) => key === keys[1])).toEqual(new Set([2]))
    expect(rowCount(withoutKeys(frames, new Set([must(keys[0])])))).toBe(1)
    expect(withoutKeys(frames, new Set())).toBe(frames)
  })
})

describe("tail state", () => {
  it("marks arrivals, holds them while paused and marks where new lines start", () => {
    let state = tailStarted(["a"])
    state = tailReceived(state, ["a", "b"], 100)
    expect(recentlyArrived(state, "b")).toBe(true)
    expect(tailExpired(state, 100)).toBe(state)
    expect(recentlyArrived(tailExpired(state, 2000), "b")).toBe(false)
    state = tailPaused(state, 200)
    expect(tailPaused(state, 300)).toBe(state)
    expect(tailReceived(state, ["b"], 300)).toBe(state)
    state = tailReceived(state, ["c", "d"], 300, new Set(["a", "b", "c", "d"]))
    expect(state.pendingCount).toBe(2)
    state = tailResumed(state, 400)
    expect(state).toMatchObject({
      paused: false,
      pendingCount: 0,
      since: { key: "c", at: 200 },
    })
    expect([...state.shownKeys]).toEqual(["a", "b", "c", "d"])
    expect(tailResumed(state, 500).since).toEqual({ key: "c", at: 200 })
  })

  it("counts recent lines in ten-second buckets", () => {
    const buckets = tailVolume(
      [290_000, 295_000, 10, Number.NaN, 400_000],
      300_000
    )
    expect(buckets).toHaveLength(30)
    expect(buckets.at(-1)?.count).toBe(2)
    expect(buckets[0]?.count).toBe(1)
  })

  it.each([
    [
      "live",
      /^Streaming since .+, 12 lines received, keeping the newest 1,000$/,
    ],
    ["connecting", /^Streaming since/],
    ["retrying", /^Reconnecting\. Streamed since/],
    ["suspended", /^Paused while the page is hidden\./],
    ["failed", /^Stopped\. Streamed since .+, kept the newest 1,000$/],
    ["off", /^Stopped\./],
  ] as const)("describes a %s stream", (connection, text) => {
    expect(tailStatusText(0, 12, 1000, "lines", connection)).toMatch(text)
  })

  it("builds the stream address and reads its events", () => {
    expect(tailUrl("lo ki", '{app="a"}', "2026-01-01T00:00:00Z", "UTC")).toBe(
      "/api/v1/datasources/lo%20ki/tail?query=%7Bapp%3D%22a%22%7D&from=2026-01-01T00%3A00%3A00Z&limit=500&timezone=UTC"
    )
    expect(tailUrl("loki", "x", null, undefined)).toBe(
      "/api/v1/datasources/loki/tail?query=x&limit=500"
    )
    const frame = componentSchemas.Frame
    expect(parseTailEvent("ready", '{"from":"x"}', frame)).toEqual({
      type: "ready",
      from: "x",
    })
    expect(
      parseTailEvent(
        "lines",
        JSON.stringify({ frames: [lines([1])], newest: "n" }),
        frame
      )
    ).toMatchObject({ type: "lines", truncated: false })
    expect(parseTailEvent("error", '{"code":"c","error":"e"}', frame)).toEqual({
      type: "error",
      code: "c",
      error: "e",
    })
    expect(parseTailEvent("lines", "{", frame)).toBeNull()
    expect(parseTailEvent("ready", "{}", frame)).toBeNull()
    expect(parseTailEvent("error", "[]", frame)).toBeNull()
    expect(parseTailEvent("other", "{}", frame)).toBeNull()
    expect(tailStartFrom(5000, 0)).toBe("1970-01-01T00:00:05.000Z")
    expect(tailStartFrom(null, 15_000)).toBe("1970-01-01T00:00:05.000Z")
    expect(tailFailureText(429, "too_many_streams", "x")).toBe(
      "You have 5 live tails open. Stop one to start another."
    )
    expect(tailFailureText(500, "internal", "boom")).toBe("boom")
  })
})

describe("volume", () => {
  const bucket = (
    start: string,
    patch: Partial<Record<"error" | "warning" | "info" | "other", number>> = {}
  ) => ({ start, error: 0, warning: 0, info: 0, other: 0, ...patch })
  const buckets = [
    bucket("2026-12-01T10:00:00Z", { error: 1, info: 4 }),
    bucket("2026-12-01T10:01:00Z", { warning: 2 }),
  ]

  it("totals and describes the bars", () => {
    expect(volumeTotals(buckets)).toEqual({
      error: 1,
      warning: 2,
      info: 4,
      other: 0,
    })
    expect(bucketTotal(must(buckets[0]), ["error"])).toBe(1)
    expect(volumeBucketText(must(buckets[0]))).toBe("5 lines: 1 error, 4 info")
    expect(volumeBucketText(bucket("x"))).toBe("0 lines")
    expect(volumeLabel(7, volumeTotals(buckets))).toBe(
      "7 lines: 1 error, 2 warning, 4 info"
    )
    expect(volumeLabel(0, volumeTotals([]))).toBe("0 lines")
    expect(selectionText({ buckets, step_ms: 60_000 }, 0, 1, "UTC")).toBe(
      "Selected 10:00 to 10:02, 7 lines"
    )
    expect(() =>
      selectionText({ buckets, step_ms: 60_000 }, 0, 5, "UTC")
    ).toThrow(RangeError)
    expect(
      selectionText(
        { buckets: [bucket("2026-12-01T23:59:30Z")], step_ms: 60_000 },
        0,
        0,
        "UTC"
      )
    ).toBe("Selected 2026-12-01 23:59 to 2026-12-02 00:00, 0 lines")
  })

  it("explains failed and partial counts", () => {
    expect(volumeFailureText("timed out.")).toBe(
      "The volume query did not finish (timed out). The lines below are complete."
    )
    expect(volumeCaption("now-1h", "now")).toBe("Volume in the last hour")
    expect(volumeCaption("2026-01-01T00:00:00Z", "2026-01-02T00:00:00Z")).toBe(
      "Volume in this range"
    )
    expect(volumeCaption("now-1d/d", "now-1d/d")).toBe("Volume yesterday")
    expect(volumeCaption("now/d", "now")).toBe("Volume so far today")
    expect(volumeCaption("now-1h", "now", "2026-12-01T10:00:00Z")).toMatch(
      /^Volume since 2026-12-01 \d\d:\d\d$/
    )
    expect(uncountedBuckets({ buckets })).toBe(0)
    expect(
      uncountedBuckets({ buckets, counted_from: "2026-12-01T10:01:00Z" })
    ).toBe(1)
    expect(
      uncountedBuckets({ buckets, counted_from: "2027-01-01T00:00:00Z" })
    ).toBe(2)
    expect(partialVolumeText("2026-12-01T10:00:00Z", true)).toMatch(
      /before it counted any lines/
    )
    expect(partialVolumeText("2026-12-01T10:00:00Z", false)).toMatch(
      /^The datasource ran out of time, so only the lines since/
    )
  })
})

describe("volume brushing", () => {
  it("maps positions to buckets and selections to times", () => {
    expect(bucketAt(50, 100, 10)).toBe(5)
    expect(bucketAt(500, 100, 10)).toBe(9)
    expect(bucketAt(5, 0, 10)).toBe(0)
    expect(selectionOf(3, 3)).toBeNull()
    expect(selectionOf(5, 2)).toEqual({ from: 2, to: 5 })
    const spans = bucketSpans([0, 60_000, 120_000], 60_000)
    expect(brushRange(spans, 2, 0)).toEqual({
      from: "1970-01-01T00:00:00.000Z",
      to: "1970-01-01T00:03:00.000Z",
    })
    expect(brushRange(spans, 1, 1)).toBeNull()
    expect(brushRange(spans, 0, 9)).toBeNull()
  })

  it.each([
    ["Home", 4, 0],
    ["End", 4, 9],
    ["ArrowRight", null, 0],
    ["ArrowRight", 9, 9],
    ["ArrowLeft", null, 9],
    ["ArrowLeft", 0, 0],
    ["Enter", 3, null],
  ] as const)("walks %s from %s", (key, current, next) => {
    expect(walkBucket(key, current, 10)).toBe(next)
  })

  it("moves a selection's edges without crossing", () => {
    expect(walkBucket("Home", null, 0)).toBeNull()
    expect(moveEdge({ from: 2, to: 3 }, "from", 1, 10)).toEqual({
      from: 2,
      to: 3,
    })
    expect(moveEdge({ from: 2, to: 5 }, "from", -1, 10)).toEqual({
      from: 1,
      to: 5,
    })
    expect(moveEdge({ from: 2, to: 9 }, "to", 1, 10)).toEqual({
      from: 2,
      to: 9,
    })
    expect(moveEdge({ from: 2, to: 3 }, "to", -1, 10)).toEqual({
      from: 2,
      to: 3,
    })
  })
})

describe("patterns", () => {
  function pattern(patch: Partial<LogPattern>): LogPattern {
    return {
      pattern: "user <*> logged in",
      count: 10,
      sample: "user 4 logged in",
      first: "2026-12-01T10:00:00Z",
      last: "2026-12-01T10:05:00Z",
      trend: [],
      level: "info",
      ...patch,
    }
  }
  function result(patch: Partially<LogPatterns>): LogPatterns {
    return fixture(componentSchemas.LogPatterns, {
      source: "server",
      lines_sampled: 0,
      lines_matched: 100,
      patterns: [],
      truncated: false,
      ...patch,
    })
  }

  it("draws a sampled trend only over the span the sample covers", () => {
    const trend = ["08:30", "09:00", "09:30", "10:00", "10:30"].map((time) => ({
      start: `2026-12-01T${time}:00Z`,
      count: 5,
    }))
    const sampled = result({
      source: "server",
      patterns: [
        pattern({ first: "2026-12-01T09:10:00Z", trend }),
        pattern({ first: "2026-12-01T10:20:00Z", trend }),
      ],
    })
    const trimmed = sampledTrends(sampled)
    expect(
      trimmed.map((item) =>
        item.trend.map((bucket) => bucket.start.slice(11, 16))
      )
    ).toEqual([
      ["09:00", "09:30", "10:00", "10:30"],
      ["09:00", "09:30", "10:00", "10:30"],
    ])
    expect(hasTrends(trimmed)).toBe(true)
    expect(sampledTrends({ ...sampled, source: "loki" })[0]?.trend).toBe(trend)
  })

  it("draws no trend when the sample covers fewer than three buckets", () => {
    const trend = ["09:00", "09:30", "10:00", "10:30"].map((time) => ({
      start: `2026-12-01T${time}:00Z`,
      count: 5,
    }))
    const trimmed = sampledTrends(
      result({ source: "server", patterns: [pattern({ trend })] })
    )
    expect(trimmed[0]?.trend).toEqual([])
    expect(hasTrends(trimmed)).toBe(false)
  })

  it("splits and matches a pattern's wildcards", () => {
    expect(patternParts("<*> took <*>ms")).toEqual([
      { text: "<*>", wildcard: true },
      { text: " took ", wildcard: false },
      { text: "<*>", wildcard: true },
      { text: "ms", wildcard: false },
    ])
    expect(patternRegex("a.b <*> (c)")).toBe("a\\.b .*? \\(c\\)")
  })

  it.each([
    ["loki", '{app="a"}', "in", "server", '{app="a"} |~ "user .*? logged in"'],
    ["loki", '{app="a"} |~ "user .*? logged in"', "in", "server", null],
    ["loki", "rate(x)", "in", "server", null],
    [
      "clickhouse",
      "SELECT * FROM otel_logs WHERE a = 1 ORDER BY Timestamp",
      "out",
      "server",
      "SELECT * FROM otel_logs WHERE (a = 1) AND NOT match(Body, 'user .*? logged in') ORDER BY Timestamp",
    ],
    ["clickhouse", "SELECT * FROM otel_logs", "in", "server", null],
    [
      "elasticsearch",
      "",
      "in",
      "elasticsearch",
      'message:"user" and message:"logged" and message:"in"',
    ],
    [
      "opensearch",
      "a:1",
      "out",
      "server",
      'a:1 and not (message:"user" and message:"logged in")',
    ],
    ["opensearch", "lucene: a", "out", "server", null],
    ["prometheus", "up", "in", "server", null],
  ] as const)(
    "filters a %s query %j by a pattern (%s)",
    (type, query, mode, source, filtered) => {
      expect(
        withPatternFilter(type, query, "user <*> logged in", mode, source)
      ).toBe(filtered)
    }
  )

  it("refuses a pattern with no words", () => {
    expect(
      withPatternFilter("loki", '{app="a"}', "<*> <*>", "in", "server")
    ).toBeNull()
  })

  it("describes coverage, shares, trends and order", () => {
    expect(
      patternsHeading(result({ patterns: [pattern({ count: 100 })] }))
    ).toBe("1 pattern covers 100% of the 100 documents the aggregation covers.")
    expect(
      patternsHeading(
        result({
          source: "loki",
          patterns: [pattern({ count: 995 })],
          lines_matched: 1000,
        })
      )
    ).toMatch(
      /^1 pattern covers 99% of the 1,000 lines the pattern index covers/
    )
    expect(
      patternsHeading(
        result({ lines_sampled: 50, patterns: [pattern({}), pattern({})] })
      )
    ).toMatch(/^2 patterns cover 40% of the newest 50 lines/)
    expect([shareText(0.054), shareText(0.456)]).toEqual(["5.4%", "46%"])
    expect(trendChange([])).toBeNull()
    expect(trendChange([{ count: 0 }, { count: 0 }, { count: 0 }])).toBeNull()
    expect(trendChange([{ count: 0 }, { count: 1 }, { count: 4 }])).toBe("new")
    expect(trendChange([{ count: 2 }, { count: 1 }, { count: 3 }])).toBe("+50%")
    expect(trendChange([{ count: 4 }, { count: 1 }, { count: 1 }])).toBe("-75%")
    expect(patternsFooter(9, 12, 3)).toBe(
      "9 of 12 patterns shown, 3 cover under 1% each"
    )
    const older = pattern({ pattern: "old", last: "2026-12-01T09:00:00Z" })
    const broken = pattern({ pattern: "broken", last: "never" })
    expect(
      sortPatterns([older, pattern({}), broken], "newest").map(
        (item) => item.pattern
      )
    ).toEqual(["user <*> logged in", "old", "broken"])
    expect(sortPatterns([older], "count")).toEqual([older])
    const many = Array.from({ length: 11 }, (_, index) =>
      pattern({ pattern: String(index), count: index === 10 ? 0 : 50 })
    )
    expect(
      smallPatterns(many, 1000).folded.map((item) => item.pattern)
    ).toEqual(["10"])
    expect(patternsErrorText(new ApiError(400, "query_invalid", "x"))).toEqual({
      text: "Patterns need a log query that selects lines.",
      retry: false,
    })
    expect(patternsErrorText(new Error("x")).retry).toBe(true)
  })
})

describe("facets", () => {
  function field(patch: Partial<FacetField>): FacetField {
    return {
      name: "level",
      kind: "field",
      exact: true,
      values: [
        { value: "error", count: 30 },
        { value: "info", count: 120 },
      ],
      truncated: false,
      ...patch,
    }
  }
  const facets: LogFacets = {
    sampled: true,
    lines_sampled: 500,
    fields: [],
    truncated: false,
  }

  it("words counts and how they were made", () => {
    expect(facetCountText(field({}), { value: "x", count: 1200 })).toBe("1,200")
    expect(
      facetCountText(field({ unit: "bytes" }), { value: "x", count: 2048 })
    ).toBe("2 KiB")
    expect(basisNote(facets, field({ exact: false }))).toBe(
      "Counted over the newest 500 lines."
    )
    expect(
      basisNote({ ...facets, sampled: false }, field({ exact: false }))
    ).toBe("The counts are approximate.")
    expect(basisNote(facets, field({ unit: "bytes" }))).toBe(
      "Counted in bytes from the stream index."
    )
    expect(basisNote(facets, field({}))).toBe(
      "Counted over every matching line."
    )
    expect(barPercent(field({}), { value: "error", count: 30 })).toBe(25)
    expect(barPercent(field({ values: [] }), { value: "x", count: 0 })).toBe(0)
    expect([kindBadge("keyword"), kindBadge("ip"), kindBadge("geo")]).toEqual([
      "k",
      "ip",
      "?",
    ])
    expect([kindTitle("column"), kindTitle("date_nanos")]).toEqual([
      "Column field",
      "Date nanos field",
    ])
    expect([topValuesTitle(1), topValuesTitle(5)]).toEqual([
      "Top value",
      "Top 5 values",
    ])
    expect(fieldsNote("elasticsearch", "logs-*", 1)).toBe(
      "From the logs-* mapping, 1 field"
    )
    expect(fieldsNote("opensearch", undefined, 1200)).toBe(
      "From the index mapping, 1,200 fields"
    )
    expect(fieldsNote("loki", undefined, 2)).toBe(
      "From the stream labels, 2 fields"
    )
    expect(fieldsNote("clickhouse", undefined, 2)).toBe(
      "From the table columns, 2 fields"
    )
    expect(fieldsNote("clickhouse", undefined, null)).toBe(
      "From the table columns"
    )
  })

  it.each([
    [
      new ApiError(400, "query_invalid", "bad query"),
      { text: "bad query", retry: false },
    ],
    [
      new ApiError(504, "query_timeout", "slow"),
      { text: expect.stringMatching(/timed out/) as string, retry: true },
    ],
    [
      new ApiError(422, "limit_exceeded", "Response too large"),
      {
        text: "The fields could not be counted: response too large.",
        retry: false,
      },
    ],
    [new Error("x"), { text: "The fields could not be counted.", retry: true }],
  ])("explains %s", (error, text) => {
    expect(facetsErrorText(error)).toEqual(text)
  })

  it("lists fields, hiding keyword twins, and splits the chosen ones", () => {
    const rows = fieldRows(
      ["msg", "service", "service.keyword", "host.keyword"],
      [field({ name: "level" })]
    )
    expect(rows.map((row) => row.name)).toEqual([
      "host.keyword",
      "level",
      "msg",
      "service",
    ])
    expect(splitFields(rows, ["service", "gone"], "")).toMatchObject({
      selected: [{ name: "service" }, { name: "gone", facet: null }],
    })
    expect(
      splitFields(rows, [], "LEV").available.map((row) => row.name)
    ).toEqual(["level"])
  })

  it("remembers whether the field list is open", () => {
    expect(storedFacetsOpen()).toBe(true)
    storeFacetsOpen(false)
    expect(storedFacetsOpen()).toBe(false)
    localStorage.clear()
  })

  it.each([
    ["elasticsearch", "", "level", "error", "in", 'level:"error"'],
    ["elasticsearch", 'level:"error"', "level", "error", "in", null],
    ["elasticsearch", "lucene: x", "level", "error", "in", null],
    [
      "loki",
      '{app="a"}',
      "level",
      "error",
      "out",
      '{app="a"} | level!="error"',
    ],
    ["loki", '{app="a"}', "bad-name", "error", "in", null],
    [
      "clickhouse",
      "SELECT * FROM otel_logs WHERE a = 1 LIMIT 5",
      "LogAttributes.user",
      "o'k",
      "in",
      "SELECT * FROM otel_logs WHERE (a = 1) AND LogAttributes['user'] = 'o\\'k' LIMIT 5",
    ],
    [
      "clickhouse",
      "SELECT * FROM otel_logs WHERE ServiceName = 'api'",
      "ServiceName",
      "api",
      "in",
      null,
    ],
    ["clickhouse", "SELECT * FROM otel_logs", "ServiceName", "api", "in", null],
    ["prometheus", "up", "job", "x", "in", null],
  ] as const)(
    "filters a %s query %j on %s",
    (type, query, name, value, mode, filtered) => {
      expect(filterQuery(type, query, name, value, mode)).toBe(filtered)
    }
  )
})

describe("line fields and links", () => {
  it("lists the most common fields not shown elsewhere", () => {
    const entries = [
      entry({
        details: [
          { name: "service", text: "a" },
          { name: "msg", text: "x" },
          { name: "a,b", text: "x" },
        ] as LogEntry["details"],
      }),
      entry({
        details: [
          { name: "service", text: "b" },
          { name: "host", text: "h" },
          { name: "env", text: "p" },
        ] as LogEntry["details"],
      }),
    ]
    expect(fieldNames(entries)).toEqual(["service", "env", "host"])
    expect(defaultColumns("elasticsearch", ["service"])).toEqual(["service"])
    expect(defaultColumns("loki", ["service"])).toEqual([])
    expect(columnList(undefined)).toEqual([])
    expect(columnList("a,b")).toEqual(["a", "b"])
    expect(columnsText([])).toBeUndefined()
    expect(moveColumn(["a", "b", "c"], "b", 1)).toEqual(["a", "c", "b"])
    expect(moveColumn(["a", "b"], "a", -1)).toEqual(["a", "b"])
  })

  it("links to a line by its time and a hash of its key", () => {
    expect(lineId(entry({ time: null }))).toBeNull()
    const id = lineId(entry({ time: 1000.7, key: "abc" }))
    expect(id).toMatch(/^1000:[0-9a-z]+$/)
    expect(lineId(entry({ time: 1000, key: "abd" }))).not.toBe(id)
    expect(
      linePermalink(
        "https://x.test/logs/a?q=1",
        entry({ time: 1000, key: "abc" })
      )
    ).toBe(
      `https://x.test/logs/a?q=1&line=${encodeURIComponent(must(id ?? undefined))}`
    )
    expect(linePermalink("https://x.test/logs/a", entry({ time: null }))).toBe(
      "https://x.test/logs/a"
    )
  })

  it("finds a line's trace and span ids", () => {
    const withIds = entry({
      details: [
        { name: "trace_id", text: "0".repeat(32) },
        { name: "TraceId", text: " 0AF7651916CD43DD8448EB211C80319C " },
        { name: "span_id", text: "zz" },
        { name: "spanId", text: "8448EB211C80319C" },
      ] as LogEntry["details"],
    })
    expect(traceIdOf(withIds)).toBe("0af7651916cd43dd8448eb211c80319c")
    expect(spanIdOf(withIds)).toBe("8448eb211c80319c")
    expect(traceIdOf(entry({}))).toBeNull()
    expect(spanIdOf(entry({}))).toBeUndefined()
    expect(traceRangeAround(3_600_000)).toEqual({ from: "0", to: "7200000" })
  })

  it("opens traces in the logs source itself, Tempo, or the first Jaeger", () => {
    const status = (patch: Partially<DatasourceStatus>) =>
      fixture(componentSchemas.DatasourceStatus, {
        source: "file",
        healthy: true,
        health_state: "healthy",
        ...patch,
      })
    const ch = status({ uid: "ch", type: "clickhouse" })
    const loki = status({ uid: "loki", type: "loki" })
    expect(traceDatasourceFor(ch, [])).toBe("ch")
    expect(
      traceDatasourceFor(loki, [
        status({ uid: "j", type: "jaeger" }),
        status({ uid: "t", type: "tempo" }),
      ])
    ).toBe("t")
    expect(
      traceDatasourceFor(loki, [status({ uid: "j", type: "jaeger" })])
    ).toBe("j")
    expect(traceDatasourceFor(loki, [loki])).toBeNull()
  })
})

describe("KQL problems", () => {
  it.each([
    [
      "(a:1 and b:2",
      "Missing a closing parenthesis for the group at column 1",
      { text: "(a:1) and b:2", label: "Apply the suggested fix" },
    ],
    ["a:1)", "A closing parenthesis has nothing to close, column 4", null],
    ["not", /^Nothing follows not|^A value is missing/, null],
    ["a:", "A value is missing, column 2", null],
    ['msg:"x', "A quoted value is never closed, column 5", null],
    [
      "+a:1 -b:2 AND c:(3",
      /^Missing a closing parenthesis/,
      { text: "a:1 not b:2 and c:(3)", label: "Rewrite as KQL" },
    ],
  ] as const)("explains %s", (text, headline, fix) => {
    const problem = problemOf(text, parseKql(text))
    expect(problem?.headline).toMatch(headline)
    expect(problem?.fix ?? null).toEqual(fix)
    expect(problem?.caret).toMatch(/\^ .+ here$/)
  })

  it.each([
    ["a:{b:1}", /^Nested queries are not supported/],
    ["*a:1", /^A field name cannot start with \*/],
    ["a:b\\ c", /^Quote the value, column/],
    ["a:1 and kql: b", /^kql: belongs at the start of the query/],
    ["(".repeat(25) + "a" + ")".repeat(25), /^The query is too large/],
    ["a:1 or or", /, column \d+$/],
  ])("names the problem in %s", (text, headline) => {
    expect(problemOf(text, parseKql(text))?.headline).toMatch(headline)
  })

  it("checks only KQL on search sources", () => {
    expect(problemOf("a:1", parseKql("a:1"))).toBeNull()
    expect(unreadableKql("a:", "loki")).toBeNull()
    expect(unreadableKql("lucene: a:", "elasticsearch")).toBeNull()
    expect(unreadableKql("kql: a:", "elasticsearch")).toMatchObject({
      start: 6,
      line: 1,
      column: 2,
    })
  })
})

describe("surrounding lines", () => {
  const detail = (name: string, text: string) => ({ name, text })

  it("asks for the line's stream, its service or every document", () => {
    const line = entry({
      details: [detail("ServiceName", "checkout")] as LogEntry["details"],
    })
    expect(
      contextQueryFor("loki", line, { app: "a", trace_id: "x" }, undefined)
    ).toBe('{app="a"}')
    expect(contextQueryFor("loki", line, { app: "a", pod: "p" }, ["pod"])).toBe(
      '{pod="p"}'
    )
    expect(
      contextQueryFor("loki", line, { trace_id: "x" }, undefined)
    ).toBeNull()
    expect(contextQueryFor("elasticsearch", line, {}, undefined)).toBe("*")
    expect(contextQueryFor("clickhouse", line, {}, undefined)).toBe(
      "SELECT Timestamp, SeverityText, Body, ServiceName, TraceId, SpanId, LogAttributes\nFROM otel_logs\nWHERE $__timeFilter(Timestamp) AND ServiceName = 'checkout'"
    )
    expect(contextQueryFor("clickhouse", entry({}), {}, undefined)).toBe(
      openingQuery("clickhouse")
    )
    expect(contextQueryFor("prometheus", line, {}, undefined)).toBeNull()
    expect([
      openingQuery("loki"),
      openingQuery("opensearch"),
      openingQuery("tempo"),
    ]).toEqual(['{service_name=~".+"}', "*", undefined])
  })

  it("opens ClickHouse with no order or limit of its own, so Sort and paging decide", () => {
    const opening = openingQuery("clickhouse")
    expect(opening).toBe(
      "SELECT Timestamp, SeverityText, Body, ServiceName, TraceId, SpanId, LogAttributes\nFROM otel_logs\nWHERE $__timeFilter(Timestamp)"
    )
    expect(opening).not.toMatch(/ORDER BY|LIMIT/i)
  })

  it("anchors on the line's nanosecond time and message", () => {
    expect(
      anchorNs(
        entry({
          details: [detail("TimeNs", "1000000001")] as LogEntry["details"],
        })
      )
    ).toBe("1000000001")
    expect(anchorNs(entry({ time: 1.4 }))).toBe("1000000")
    expect(anchorNs(entry({ time: null }))).toBeNull()
    const matches = anchorMatcher(entry({ time: 5, message: "a" }))
    expect([
      matches(entry({ time: 5, message: "a" })),
      matches(entry({ time: 5, message: "b" })),
      matches(entry({ time: 6, message: "a" })),
    ]).toEqual([true, false, false])
  })

  it("puts earlier lines oldest first, then the line, then later lines", () => {
    const anchor = lines([5], ["anchor"])
    const selected = entry({
      details: [
        {
          name: "Line",
          field: must(anchor.fields[1]),
          frame: anchor,
          index: 0,
        },
      ],
    })
    expect(anchorFrames(selected)[0]?.fields[1]?.values).toEqual(["anchor"])
    expect(anchorFrames(entry({}))).toEqual([])
    const merged = contextFrames(
      {
        anchor: "x",
        before: { frames: [lines([4, 3], ["b1", "b2"])], truncated: false },
        after: { frames: [lines([6], ["a1"])], truncated: false },
      },
      anchorFrames(selected)
    )
    expect(merged.flatMap((frame) => frame.fields[1]?.values)).toEqual([
      "b2",
      "b1",
      "anchor",
      "a1",
    ])
    expect([moreLines(50), moreLines(495)]).toEqual([60, 500])
  })
})

describe("tickPlacement", () => {
  it("keeps the first label inward and ends the last label at the strip's edge", () => {
    expect(tickPlacement(0, 60)).toEqual({
      shift: "translate-x-0",
      edge: { left: "0%" },
    })
    expect(tickPlacement(30, 60)).toEqual({
      shift: "-translate-x-1/2",
      edge: { left: "50%" },
    })
    expect(tickPlacement(59, 60)).toEqual({
      shift: "translate-x-0",
      edge: { right: "0%" },
    })
  })
})

describe("level filter", () => {
  it("says the chips filter the page and names the levels found missing", () => {
    expect(levelFilterText(new Set(["info", "other"]))).toBe(
      "Showing only Error, Warning lines on this page"
    )
    expect(levelEmptyTitle(new Set(["warning", "info", "other"]))).toBe(
      "No Error lines on this page"
    )
    expect(levelEmptyTitle(new Set(["info", "other"]))).toBe(
      "No Error or Warning lines on this page"
    )
    expect(newestLevelsLabel(new Set(["warning", "info", "other"]))).toBe(
      "Show the newest Error lines"
    )
  })

  it("finds the newest bucket that holds the chosen levels", () => {
    const volume = fixture(componentSchemas.LogVolume, {
      step_ms: 60_000,
      total: 6,
      partial: false,
      buckets: ["10:00", "10:01", "10:02"].map((time, index) => ({
        start: `2026-12-01T${time}:00.000Z`,
        error: index === 2 ? 0 : 1,
        warning: 0,
        info: 1,
        other: 0,
      })),
    })
    expect(newestBucketWith(volume, ["error"])).toEqual({
      from: "2026-12-01T10:01:00.000Z",
      to: "2026-12-01T10:02:00.000Z",
    })
    expect(newestBucketWith(volume, ["warning"])).toBeNull()
  })

  it("moves to the newest level lines, then on through the pages once the range is that bucket", () => {
    const bucket = { from: "2026-12-01T10:01:00Z", to: "2026-12-01T10:01:01Z" }
    const hour = { from: "now-1h", to: "now" }
    const more = { page: 2, hasNext: true }
    expect(newestLevelsMove(bucket, hour, more)).toEqual(bucket)
    expect(newestLevelsMove(bucket, bucket, more)).toEqual({ page: 3 })
    expect(
      newestLevelsMove(bucket, bucket, { page: 2, hasNext: false })
    ).toBeNull()
    expect(newestLevelsMove(bucket, bucket, null)).toBeNull()
    expect(newestLevelsMove(null, hour, more)).toBeNull()
  })
})
