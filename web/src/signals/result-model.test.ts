import { describe, expect, it } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture } from "@/test/api-fixtures"

import {
  cardsShown,
  chipLabel,
  durationText,
  explorerLink,
  languageLabel,
  openLabel,
  resultCount,
  summaryLine,
  type RunResult,
  seriesNames,
} from "./result-model"
import {
  clampedRange,
  explorerQuery,
  explorerScope,
  type ExplorerView,
} from "./explorer-context"

function result(patch: Partial<RunResult> = {}): RunResult {
  return fixture(componentSchemas.RunResult, {
    signal: "logs",
    datasource_uid: "loki",
    language: "logql",
    query: '{service="payment"} |= "timeout"',
    from: "2026-12-12T13:00:00Z",
    to: "2026-12-12T14:00:00Z",
    summary: "1,512 lines · 3 patterns",
    snapshot: { histogram: [], patterns: [], lines: [] },
    ...patch,
  })
}

describe("result cards", () => {
  const three = [result(), result({ query: "b" }), result({ query: "c" })]

  it("shows at most 2 under an ask or an investigation and all of a search", () => {
    expect(cardsShown(three, "ask")).toHaveLength(2)
    expect(cardsShown(three, "investigate")).toHaveLength(2)
    expect(cardsShown(three, "search")).toHaveLength(3)
    expect(cardsShown(undefined, "search")).toEqual([])
  })

  it("names the language", () => {
    expect(languageLabel("logql")).toBe("LogQL")
    expect(languageLabel("traceql")).toBe("TraceQL")
    expect(languageLabel("promql")).toBe("PromQL")
  })

  it("reads the count from the summary when it has one", () => {
    expect(resultCount(result())).toEqual({ count: 1512, noun: "lines" })
    expect(
      resultCount(result({ summary: "312 traces · slowest first" }))
    ).toEqual({ count: 312, noun: "traces" })
    expect(resultCount(result({ summary: "p95 now 1.8 s" }))).toBeNull()
    expect(openLabel(result())).toBe("Open in Logs · 1,512 lines")
    expect(
      openLabel(result({ signal: "metrics", summary: "p95 now 1.8 s" }))
    ).toBe("Open in Metrics")
    expect(openLabel(result({ summary: "1 line" }))).toBe(
      "Open in Logs · 1 line"
    )
  })

  it("labels the explorer chip with the lines on screen", () => {
    expect(chipLabel({ count: 418, noun: "lines" })).toBe(
      "These results · 418 lines"
    )
    expect(chipLabel(null)).toBe("These results")
  })

  it("puts the window and the counts in one line", () => {
    expect(summaryLine(result())).toContain("1,512 lines · 3 patterns")
    expect(summaryLine(result({ summary: "" }))).not.toMatch(/·\s*$/)
  })

  it("names its duration", () => {
    expect(durationText(31_400)).toBe("31.4 s")
    expect(durationText(420)).toBe("420 ms")
  })
})

describe("explorerLink", () => {
  const origin = { chat: "c1", message: "m1" }

  it("goes to the explorer of the signal with the query, range and chat", () => {
    const logs = explorerLink(result(), origin)
    expect(logs.to).toBe("/logs/$datasourceUid")
    expect(logs.params).toEqual({ datasourceUid: "loki" })
    expect(logs.search).toEqual({
      q: '{service="payment"} |= "timeout"',
      from: String(Date.parse("2026-12-12T13:00:00Z")),
      to: String(Date.parse("2026-12-12T14:00:00Z")),
      chat: "c1",
      message: "m1",
    })
    expect(
      explorerLink(
        result({ signal: "traces", datasource_uid: "tempo" }),
        origin
      ).to
    ).toBe("/traces/$datasourceUid")
    expect(
      explorerLink(
        result({ signal: "metrics", datasource_uid: "prom" }),
        origin
      ).to
    ).toBe("/explore/metrics/$datasourceUid")
  })

  it("leaves the chat out when the card has none", () => {
    expect(explorerLink(result(), null).search).not.toHaveProperty("chat")
  })
})

describe("the explorer's view of a chat", () => {
  const view: ExplorerView = {
    signal: "logs",
    datasourceUid: "loki",
    datasourceType: "loki",
    query: '{a="b"}',
    range: { from: "now-1h", to: "now" },
    count: null,
  }

  it("scopes a new chat to the signal, source and window", () => {
    expect(explorerScope(view)).toEqual({
      from: "now-1h",
      to: "now",
      datasourceUids: ["loki"],
      signal: "logs",
    })
  })

  it("carries the query on screen as a query reference with its source, language and range", () => {
    expect(explorerQuery(view)).toEqual({
      state: "ready",
      ref: {
        kind: "query",
        parent_id: "loki",
        query: '{a="b"}',
        language: "logql",
        from: "now-1h",
        to: "now",
      },
    })
  })

  it("names the language from the signal and the source type", () => {
    const language = (patch: Partial<typeof view>) => {
      const query = explorerQuery({ ...view, ...patch })
      return query.state === "ready" ? query.ref.language : undefined
    }
    expect(language({ signal: "metrics", datasourceType: "prometheus" })).toBe(
      "promql"
    )
    expect(language({ datasourceType: "clickhouse" })).toBe("sql")
    expect(
      language({
        datasourceType: "elasticsearch",
        queryLanguage: "lucene",
        query: "status:500",
      })
    ).toBe("lucene")
    expect(
      language({ datasourceType: "elasticsearch", query: "status:500" })
    ).toBe("kql")
    expect(
      language({
        datasourceType: "opensearch",
        query: "lucene: status:[500 TO 599]",
      })
    ).toBe("lucene")
    expect(
      language({ datasourceType: "elasticsearch", query: '{"query":{}}' })
    ).toBeUndefined()
    expect(language({ datasourceType: "splunk" })).toBeUndefined()
    const traces = { signal: "traces" as const, datasourceType: "tempo" }
    expect(language({ ...traces, query: "{ duration > 2s }" })).toBe("traceql")
    expect(language({ ...traces, query: "service.name=cart" })).toBe("tags")
    expect(language({ signal: "traces", datasourceType: "jaeger" })).toBe(
      "tags"
    )
  })

  it("carries no reference without a query and says when the query is too long for one", () => {
    expect(explorerQuery({ ...view, query: undefined })).toEqual({
      state: "none",
    })
    expect(explorerQuery({ ...view, query: "  " })).toEqual({ state: "none" })
    expect(explorerQuery({ ...view, query: "x".repeat(1001) })).toEqual({
      state: "too_long",
    })
    expect(explorerQuery({ ...view, query: "x".repeat(1000) }).state).toBe(
      "ready"
    )
  })

  it("clamps a range over 400 days to its last 400 days and keeps any other", () => {
    const day = 86_400_000
    const now = Date.parse("2026-12-12T12:00:00Z")
    expect(clampedRange({ from: "now-1h", to: "now" }, now)).toEqual({
      from: "now-1h",
      to: "now",
    })
    const to = String(now)
    expect(clampedRange({ from: String(now - 400 * day), to }, now)).toEqual({
      from: String(now - 400 * day),
      to,
    })
    expect(clampedRange({ from: String(now - 500 * day), to }, now)).toEqual({
      from: String(now - 400 * day),
      to,
    })
  })

  it("sends a clamped range in the scope and the query reference", () => {
    const day = 86_400_000
    const end = Date.parse("2026-12-12T12:00:00Z")
    const long = {
      ...view,
      range: { from: String(end - 1000 * day), to: String(end) },
    }
    const clamped = { from: String(end - 400 * day), to: String(end) }
    expect(explorerScope(long)).toMatchObject(clamped)
    expect(explorerQuery(long)).toMatchObject({
      state: "ready",
      ref: clamped,
    })
  })
})

describe("seriesNames", () => {
  const points = [[1, 2]]

  it("names each series by the labels that tell them apart", () => {
    expect(
      seriesNames([
        { name: "Value", labels: { job: "otel", service: "cart" }, points },
        { name: "Value", labels: { job: "otel", service: "ad" }, points },
      ])
    ).toEqual(["cart", "ad"])
  })

  it("keeps the names of series without telling labels", () => {
    expect(
      seriesNames([
        { name: "p95", points },
        { name: "p99", points },
      ])
    ).toEqual(["p95", "p99"])
  })
})
