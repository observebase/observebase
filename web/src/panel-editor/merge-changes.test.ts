import { describe, expect, it } from "vitest"

import type { DataPanel, DataQuery } from "@/spec"

import { overlappingChanges, rebasePanel } from "./changes"

const base: DataPanel = {
  id: "s1",
  type: "timeseries",
  title: "Errors",
  gridPos: { x: 0, y: 0, w: 12, h: 4 },
  datasource: "prom",
  display: { legend: "bottom", tooltip: "all" },
  queries: [{ query: "up" }, { query: "down", legend: "d" }],
}

const panel = (patch: Partial<DataPanel>): DataPanel => ({ ...base, ...patch })

function overlapKeys(mine: Partial<DataPanel>, theirs: Partial<DataPanel>) {
  return overlappingChanges(base, panel(mine), panel(theirs)).map(
    (overlap) => overlap.key
  )
}

function merged(mine: Partial<DataPanel>, theirs: Partial<DataPanel>) {
  const result = rebasePanel(base, panel(mine), panel(theirs))
  if (!("queries" in result)) throw new Error("expected a data panel")
  return result
}

describe("saving a panel on top of a newer version", () => {
  it("keeps the display options someone else changed", () => {
    const mine = { display: { legend: "right", tooltip: "all" } }
    const theirs = { display: { legend: "bottom", tooltip: "single" } }
    expect(overlapKeys(mine, theirs)).toEqual([])
    expect(merged(mine, theirs).display).toEqual({
      legend: "right",
      tooltip: "single",
    })
  })

  it("clears the display once both sides cleared their part", () => {
    expect(
      merged({ display: { tooltip: "all" } }, { display: { legend: "bottom" } })
    ).not.toHaveProperty("display")
  })

  it("drops their display options the new panel type does not have", () => {
    const mine = { type: "stat" as const, display: { colorMode: "value" } }
    const theirs = { display: { ...base.display, legendValues: ["max"] } }
    expect(merged(mine, theirs).display).toEqual({ colorMode: "value" })
  })

  it.each<[string, DataQuery[], DataQuery[], DataQuery[]]>([
    [
      "their edit of another query",
      [{ query: "up == 0" }, { query: "down", legend: "d" }],
      [{ query: "up" }, { query: "down", legend: "theirs" }],
      [{ query: "up == 0" }, { query: "down", legend: "theirs" }],
    ],
    [
      "their legend beside your query text",
      [{ query: "up == 0" }, { query: "down", legend: "d" }],
      [
        { query: "up", legend: "theirs" },
        { query: "down", legend: "d" },
      ],
      [
        { query: "up == 0", legend: "theirs" },
        { query: "down", legend: "d" },
      ],
    ],
    [
      "a query they added",
      [{ query: "up == 0" }, { query: "down", legend: "d" }],
      [...base.queries, { query: "new" }],
      [{ query: "up == 0" }, { query: "down", legend: "d" }, { query: "new" }],
    ],
    [
      "your removal beside their edit",
      [{ ref: "B", query: "down", legend: "d" }],
      [{ query: "up" }, { query: "down > 1", legend: "d" }],
      [{ ref: "B", query: "down > 1", legend: "d" }],
    ],
    [
      "their removal beside your edit",
      [{ query: "up == 0" }, { query: "down", legend: "d" }],
      [{ query: "up" }],
      [{ query: "up == 0" }],
    ],
  ])("merges queries: %s", (_, mine, theirs, expected) => {
    expect(overlapKeys({ queries: mine }, { queries: theirs })).toEqual([])
    expect(merged({ queries: mine }, { queries: theirs }).queries).toEqual(
      expected
    )
  })

  it("keeps the names of the queries that move up", () => {
    const three = [...base.queries, { query: "third" }]
    const result = rebasePanel(
      panel({ queries: three }),
      panel({
        queries: [
          { query: "up" },
          { ref: "C", query: "third", legend: "mine" },
        ],
      }),
      panel({ queries: [{ query: "up > 1" }, ...three.slice(1)] })
    )
    expect(result).toHaveProperty("queries", [
      { query: "up > 1" },
      { ref: "C", query: "third", legend: "mine" },
    ])
  })

  it.each<[string, DataQuery[], DataQuery[], string[]]>([
    [
      "both edited the text",
      [{ query: "mine" }, { query: "down", legend: "d" }],
      [{ query: "theirs" }, { query: "down", legend: "d" }],
      ["queries.A.query"],
    ],
    [
      "you edited what they removed",
      [{ query: "up" }, { query: "mine", legend: "d" }],
      [{ query: "up" }],
      ["queries.B.query"],
    ],
    [
      "you removed what they edited",
      [{ query: "up" }],
      [{ query: "up" }, { query: "theirs", legend: "d" }],
      ["queries.B.removed"],
    ],
  ])("says so and keeps yours when %s", (_, mine, theirs, keys) => {
    expect(overlapKeys({ queries: mine }, { queries: theirs })).toEqual(keys)
    expect(merged({ queries: mine }, { queries: theirs }).queries).toEqual(mine)
  })

  it("reports thresholds both sides changed, because one list replaces the other", () => {
    const mine = {
      thresholds: [{ value: 80, color: "critical" }],
    } satisfies Partial<DataPanel>
    const theirs = {
      thresholds: [{ value: 50, color: "warning" }],
    } satisfies Partial<DataPanel>
    expect(overlapKeys(mine, theirs)).toEqual(["thresholds.critical"])
    expect(merged(mine, theirs).thresholds).toEqual(mine.thresholds)
    expect(overlapKeys(mine, mine)).toEqual([])
  })
})
