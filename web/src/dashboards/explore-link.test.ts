import { describe, expect, it } from "vitest"

import type { DataPanel } from "@/spec"

import {
  exploreProblemText,
  exploreTarget,
  type ExploreProblem,
} from "./explore-link"

const types: Record<string, string> = {
  prom: "prometheus",
  loki: "loki",
  ch: "clickhouse",
  tempo: "tempo",
  other: "graphite",
}

function panel(partial: Partial<DataPanel>): DataPanel {
  return {
    id: "p",
    type: "timeseries",
    title: "P",
    gridPos: { x: 0, y: 0, w: 12, h: 4 },
    datasource: "prom",
    queries: [{ query: "up" }],
    ...partial,
  }
}

const resolve = (ref: string) =>
  ref === "${ds}" ? "prom" : ref in types ? ref : undefined
const typeOf = (uid: string) => types[uid]
const range = { from: "now-1h", to: "now" }

describe("opening a panel's query in an explorer", () => {
  it.each([
    [
      panel({}),
      { to: "/explore/metrics/$datasourceUid", search: { q: "up", ...range } },
      "Open in Metrics",
    ],
    [
      panel({
        type: "table",
        queries: [
          { query: "up", hide: true },
          { query: "rate(x[1m])" },
          { query: "b" },
        ],
      }),
      { search: { q: "rate(x[1m])", mode: "table", ...range } },
      "Open in Metrics (first query)",
    ],
    [
      panel({ queries: [{ query: "up", instant: true }] }),
      { search: { q: "up", mode: "table", ...range } },
      "Open in Metrics",
    ],
    [
      panel({ datasource: "loki", queries: [{ query: '{a="b"}' }] }),
      { to: "/logs/$datasourceUid" },
      "Open in Logs",
    ],
    [
      panel({ type: "logs", datasource: "ch", queries: [{ query: "x" }] }),
      { to: "/logs/$datasourceUid" },
      "Open in Logs",
    ],
    [
      panel({
        type: "traces",
        datasource: "tempo",
        queries: [{ query: "{}" }],
      }),
      { to: "/traces/$datasourceUid" },
      "Open in Traces",
    ],
  ])("opens %#", (input, target, label) => {
    expect(exploreTarget(input, resolve, typeOf, range)).toMatchObject({
      opening: { target, label },
    })
  })

  it("opens the query the panel ran when its text uses variables", () => {
    const input = panel({ queries: [{ query: "up{job=$job}" }] })
    expect(
      exploreTarget(input, resolve, typeOf, {}, () => 'up{job="api"}')
    ).toMatchObject({
      opening: { target: { search: { q: 'up{job="api"}' } } },
    })
  })

  it.each<
    [
      DataPanel,
      ExploreProblem,
      ((uid: string) => string | undefined) | undefined,
    ]
  >([
    [panel({ queries: [{ query: "up", hide: true }] }), "no-query", typeOf],
    [panel({ datasource: "gone" }), "no-datasource", typeOf],
    [panel({}), "datasources-not-loaded", undefined],
    [panel({ datasource: "ch" }), "not-a-search", typeOf],
    [panel({ datasource: "other" }), "no-explorer", typeOf],
    [
      panel({ type: "traces", datasource: "ch" }),
      "clickhouse-traces-query",
      typeOf,
    ],
    [
      panel({ queries: [{ query: "up{job=${job}}" }] }),
      "uses-variables",
      typeOf,
    ],
  ])("refuses %# with %s", (input, problem, types) => {
    expect(exploreTarget(input, resolve, types, range)).toEqual({ problem })
  })

  it.each<[ExploreProblem, string]>([
    ["no-query", "no query to open"],
    ["datasources-not-loaded", "datasources not loaded"],
    ["no-explorer", "no explorer for this datasource"],
    ["not-a-search", "its query is not a log or trace search"],
    ["no-datasource", "no datasource"],
    ["uses-variables", "variables not resolved yet"],
    ["clickhouse-traces-query", "SQL trace search is not supported"],
  ])("explains %s", (problem, text) => {
    expect(exploreProblemText(problem)).toBe(text)
  })
})
