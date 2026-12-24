import { describe, expect, it } from "vitest"

import type { DataPanel } from "@/spec"

import {
  changeSummary,
  defaultSaveSummary,
  normalisePanel,
  overlappingChanges,
  panelChanges,
  queryChanged,
  rebasePanel,
} from "./changes"

const base: DataPanel = {
  id: "s1",
  type: "timeseries",
  title: "Errors",
  gridPos: { x: 0, y: 0, w: 12, h: 4 },
  datasource: "prom",
  unit: "short",
  display: { legendShow: false },
  thresholds: [
    { color: "green" },
    { value: 80, color: "critical" },
    { value: 50, color: "#ff0000" },
  ],
  queries: [{ query: "up" }, { query: "down", legend: "d" }],
}

const labels = (draft: Partial<DataPanel>) =>
  panelChanges(base, { ...base, ...draft }).map((change) => change.label)

describe("the panel's changes", () => {
  it.each([
    [{}, []],
    [{ title: " Errors " }, []],
    [{ title: "5xx" }, ["title"]],
    [{ type: "stat" }, ["panel type"]],
    [{ datasource: "loki", unit: "percent" }, ["datasource", "unit"]],
    [
      { description: "d", gridPos: { x: 0, y: 0, w: 6, h: 4 }, custom: 1 },
      ["custom", "description", "position"],
    ],
    [
      { display: { legendShow: true, wrap: true } },
      ["legend columns", "line wrap"],
    ],
    [
      {
        thresholds: [
          { color: "blue" },
          { value: 90, color: "critical" },
          { value: 60, color: "#ff0000" },
        ],
      },
      ["critical threshold", "threshold", "base color"],
    ],
    [
      {
        queries: [
          { query: "up2" },
          { query: "down", legend: "e", datasource: "x", instant: true },
        ],
      },
      ["query A", "legend B", "query B datasource", "query B options"],
    ],
    [{ queries: [{ query: "up" }] }, ["removed query B"]],
    [
      {
        queries: [
          { query: "up" },
          { query: "down", legend: " d " },
          { query: "c" },
        ],
      },
      ["new query C"],
    ],
    [{ queries: [{ query: "up2" }] }, ["query", "removed query B"]],
    [
      {
        queries: [
          { query: "up" },
          { ref: "B", expression: { type: "math", math: "$A + 1" } },
        ],
      },
      ["expression B"],
    ],
    [
      { queries: [{ query: "up" }, { ref: "B", source: { panel: "s2" } }] },
      ["reused panel B"],
    ],
  ] as [Partial<DataPanel> & Record<string, unknown>, string[]][])(
    "lists %j",
    (draft, expected) => {
      expect(labels(draft)).toEqual(expected)
    }
  )

  it("ignores a ref that only names the same position and legend spaces", () => {
    expect(
      queryChanged({ query: "a" }, { ref: "A", query: "a", legend: " " })
    ).toBe(false)
    expect(
      normalisePanel({
        ...base,
        title: " x ",
        queries: [{ query: "q", legend: " l " }],
      })
    ).toMatchObject({
      title: "x",
      queries: [{ query: "q", legend: "l" }],
    })
  })

  it.each([
    [[], "No changes"],
    [[{ key: "a", label: "title" }], "1 change: title"],
    [
      ["a", "b", "c", "d", "e"].map((key) => ({ key, label: key })),
      "5 changes: a, b, c, and 2 more",
    ],
  ])("summarises %j", (changes, text) => {
    expect(changeSummary(changes)).toBe(text)
  })

  it("names the save by its first changes and stays short", () => {
    const changes = ["title", "unit", "datasource", "type"].map((label) => ({
      key: label,
      label,
    }))
    expect(defaultSaveSummary(changes.slice(0, 1), " Errors ")).toBe(
      'Changed title in "Errors"'
    )
    expect(defaultSaveSummary(changes, "Errors")).toMatch(
      /^Changed title, unit and datasource and more in "Errors"$/
    )
    expect(
      Array.from(defaultSaveSummary(changes, "😀".repeat(600)))
    ).toHaveLength(500)
  })

  it("finds the changes both sides made and shows both values", () => {
    const draft = { ...base, title: "Mine", unit: "percent" as const }
    const latest = { ...base, title: "Theirs", display: { legendShow: true } }
    expect(overlappingChanges(base, draft, latest)).toEqual([
      { key: "title", label: "title", theirs: "Theirs", yours: "Mine" },
    ])
  })

  it("rebases only the keys the draft changed onto the latest panel", () => {
    const withoutUnit: DataPanel = { ...base }
    delete withoutUnit.unit
    const draft = { ...withoutUnit, title: "Mine" }
    const latest = { ...base, display: { legendShow: true } }
    expect(rebasePanel(base, draft, latest)).toEqual({
      ...withoutUnit,
      title: "Mine",
      display: { legendShow: true },
    })
  })
})
