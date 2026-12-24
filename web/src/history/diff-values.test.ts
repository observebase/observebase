import { describe, expect, it } from "vitest"

import {
  formatValue,
  limitBlocks,
  shouldLabelQueries,
  type ValueBlock,
} from "./diff-values"

const titles = {
  from: new Map([
    ["p1", "Old CPU"],
    ["p2", "Errors"],
  ]),
  to: new Map([["p1", "CPU"]]),
}

function format(field: string, value: unknown, labelQueries = false) {
  return formatValue(field, value, titles, false, labelQueries)
}

describe("diff values", () => {
  it.each<[string, boolean, unknown[], boolean]>([
    ["queries", true, [[{ query: "a" }, { query: "b" }]], false],
    ["queries", false, [[{ query: "a" }]], false],
    ["queries", false, [[{ query: "a" }, { query: "b" }]], true],
    ["queries", false, [[{ query: "a", ref: "" }]], false],
    ["queries", false, [null, [{ query: "a", ref: "Q" }]], true],
    ["queries", false, [[]], false],
    ["queries", false, [[{ query: 1 }]], false],
    ["queries", false, [[{ ref: "A" }]], false],
    ["queries", false, [[{ query: "a", ref: 2 }]], false],
    ["queries", false, [[[]], ["a"]], false],
    ["title", false, [[{ query: "a" }, { query: "b" }]], false],
  ])(
    "labels queries in %s (reordered %s) for %j: %s",
    (field, reorder, values, labelled) => {
      expect(shouldLabelQueries(field, reorder, ...values)).toBe(labelled)
    }
  )

  it("lists a new order by panel title, query ref or key", () => {
    expect(
      formatValue("panel order", ["p1", "p2", "p3"], titles, true, false)
    ).toEqual([{ text: "1. CPU\n2. Errors\n3. p3", options: "" }])
    expect(formatValue("query order", ["B", "A"], titles, true, false)).toEqual(
      [{ text: "1. Query B\n2. Query A", options: "" }]
    )
    expect(formatValue("tags", ["x"], titles, true, false)).toEqual([
      { text: "1. x", options: "" },
    ])
  })

  it("shows each query with its options, labelled when asked", () => {
    const queries = [
      {
        ref: "A",
        query: "up",
        hide: true,
        instant: false,
        legend: "{{job}}",
        step: 30,
        extra: undefined,
      },
      { ref: "", query: "rate(x[5m])", range: true },
    ]
    expect(format("queries", queries, true)).toEqual([
      {
        label: "Query A",
        text: "up",
        options: "hidden, legend: {{job}}, step: 30",
      },
      { label: "Query B", text: "rate(x[5m])", options: "range" },
    ])
    expect(format("queries", [{ query: "up" }])).toEqual([
      { label: undefined, text: "up", options: "" },
    ])
  })

  it("summarises a whole panel with its queries and its JSON", () => {
    const panel = {
      type: "stat",
      title: "CPU",
      gridPos: { x: 0, y: 0, w: 6, h: 4 },
      queries: [{ query: "up" }],
    }
    expect(format("panels.p1", panel)).toEqual([
      { label: "Panel", text: "CPU · stat", options: "" },
      { label: "Query A", text: "up", options: "" },
      { text: JSON.stringify(panel, null, 2), options: "", json: true },
    ])
    expect(
      format("panels.p1", { type: "text", title: "", gridPos: {} })[0]?.text
    ).toBe("text")
  })

  it.each<[unknown]>([
    [{ type: "stat", gridPos: null }],
    [{ type: 1, gridPos: {} }],
    [{ type: "stat" }],
  ])("writes %j as JSON when it is not a whole panel", (value) => {
    expect(format("panels.p1", value)).toEqual([
      { text: JSON.stringify(value, null, 2), options: "" },
    ])
  })

  it("shows a changed query, or its text, under its ref", () => {
    expect(
      format("queries.B", { query: "up", ref: "B", interval: "1m" })
    ).toEqual([{ label: "Query B", text: "up", options: "interval: 1m" }])
    expect(format("queries.B.query", "sum(up)")).toEqual([
      { label: "Query B", text: "sum(up)", options: "" },
    ])
  })

  it.each<[string, unknown, string]>([
    ["queries.B.legend", "{{job}}", "{{job}}"],
    ["queries.B.step", 30, "30"],
    ["queries.B", "gone", "gone"],
    ["queries.1", { query: "x" }, '{\n  "query": "x"\n}'],
    ["title", undefined, ""],
    ["title", () => 1, ""],
    ["tags", ["a"], '[\n  "a"\n]'],
  ])("writes %s = %j as plain text", (field, value, text) => {
    expect(format(field, value)).toEqual([{ text, options: "" }])
  })

  it("writes options that JSON cannot hold as empty", () => {
    expect(format("queries", [{ query: "up", fn: () => 1 }])[0]?.options).toBe(
      "fn: "
    )
  })
})

describe("limit blocks", () => {
  const json: ValueBlock = { text: "{}", options: "", json: true }

  it("keeps every block that fits, and JSON whatever its size", () => {
    const blocks = [
      { text: "abc", options: "de" },
      json,
      { text: "f", options: "" },
    ]
    expect(limitBlocks(blocks, 6)).toEqual({ blocks, cut: false })
  })

  it("cuts at the block past the limit", () => {
    expect(
      limitBlocks(
        [
          { text: "abc", options: "" },
          { text: "d", options: "" },
        ],
        3
      )
    ).toEqual({ blocks: [{ text: "abc", options: "" }], cut: true })
  })

  it.each<[ValueBlock, number, ValueBlock]>([
    [{ text: "ab", options: "cdef" }, 4, { text: "ab", options: "cd..." }],
    [{ text: "abcdef", options: "gh" }, 4, { text: "ab...", options: "gh" }],
    [
      { text: "abcdef", options: "ghijk" },
      4,
      { text: "...", options: "ghij..." },
    ],
  ])("shortens %j to %i characters", (block, limit, shortened) => {
    expect(limitBlocks([block], limit)).toEqual({
      blocks: [shortened],
      cut: true,
    })
  })
})
