import { describe, expect, it } from "vitest"

import type { Anchor } from "../anchors"
import {
  hides,
  hitTest,
  locate,
  rangeTest,
  type HeatmapAnchorLayout,
} from "./anchors"

const layout: HeatmapAnchorLayout = {
  body: { width: 220, height: 120 },
  origin: { x: 10, y: 10 },
  plot: { width: 200, height: 100 },
  model: {
    xs: [0, 60_000, 120_000, 180_000],
    rows: [
      { label: "low", range: "0-1" },
      { label: "high", range: "1-2" },
    ],
    cells: [
      [1, null, 3, 4],
      [5, 6, 7, 8],
    ],
  },
  format: (value) => `${String(value)} req`,
}

const iso = (ms: number) => new Date(ms).toISOString()
const pos = { x: 0, y: 0 }
const withXs = (xs: number[]) => ({ ...layout, model: { ...layout.model, xs } })

describe("heatmap anchors", () => {
  it.each<[string, { x: number; y: number }, Partial<Anchor> | null]>([
    [
      "a bottom cell",
      { x: 35, y: 85 },
      { kind: "heat_cell", from: iso(0), category: "low", shown: "1 req" },
    ],
    [
      "a cell without a value",
      { x: 85, y: 85 },
      { kind: "heat_cell", from: iso(60_000), category: "low" },
    ],
    [
      "a top cell",
      { x: 35, y: 35 },
      { kind: "heat_cell", from: iso(0), category: "high", shown: "5 req" },
    ],
    [
      "the far corner",
      { x: 210, y: 10 },
      {
        kind: "heat_cell",
        from: iso(180_000),
        category: "high",
        shown: "8 req",
      },
    ],
    ["nothing outside the plot", { x: 5, y: 5 }, null],
  ])("hit-tests %s", (_name, point, expected) => {
    const hit = hitTest(layout, point)
    if (expected === null) expect(hit).toBeNull()
    else expect(hit).toEqual(expect.objectContaining(expected))
    if (expected?.shown === undefined) expect(hit?.shown).toBeUndefined()
  })

  it("hit-tests nothing without columns or a plot", () => {
    expect(hitTest(withXs([]), { x: 35, y: 35 })).toBeNull()
    expect(
      hitTest({ ...layout, plot: { width: 0, height: 100 } }, { x: 10, y: 35 })
    ).toBeNull()
  })

  it("tests a range either way round, reaching past the last column", () => {
    const range = { kind: "range", from: iso(30_000), to: iso(150_000) }
    expect(rangeTest(layout, { x: 35, y: 50 }, { x: 135, y: 50 })).toEqual(
      expect.objectContaining(range)
    )
    expect(rangeTest(layout, { x: 135, y: 50 }, { x: 35, y: 50 })).toEqual(
      expect.objectContaining(range)
    )
    expect(rangeTest(layout, { x: 10, y: 50 }, { x: 210, y: 50 })).toEqual(
      expect.objectContaining({ from: iso(0), to: iso(240_000) })
    )
    expect(rangeTest(layout, { x: 0, y: 0 }, { x: 60, y: 50 })).toBeNull()
    expect(
      rangeTest(withXs([0]), { x: 35, y: 50 }, { x: 135, y: 50 })
    ).toBeNull()
  })

  it.each<[string, Anchor, object | null]>([
    [
      "a top cell",
      { kind: "heat_cell", pos, from: iso(60_000), category: "high" },
      { x: 60, y: 10, width: 50, height: 50 },
    ],
    [
      "a bottom cell",
      { kind: "heat_cell", pos, from: iso(0), category: "low" },
      { x: 10, y: 60, width: 50, height: 50 },
    ],
    [
      "a cell of an unknown bucket",
      { kind: "heat_cell", pos, from: iso(0), category: "none" },
      null,
    ],
    [
      "a range",
      { kind: "range", pos, from: iso(30_000), to: iso(150_000) },
      { x: 35, y: 10, width: 100, height: 100 },
    ],
    [
      "a range clipped to the plot",
      { kind: "range", pos, from: iso(-60_000), to: iso(600_000) },
      { x: 10, y: 10, width: 200, height: 100 },
    ],
    [
      "a range that ends before it starts",
      { kind: "range", pos, from: iso(150_000), to: iso(30_000) },
      null,
    ],
    ["a series", { kind: "series", pos, series: { name: "x" } }, null],
  ])("locates %s", (_name, anchor, rect) => {
    const found = locate(layout, anchor)
    if (rect === null) expect(found).toBeNull()
    else expect(found).toEqual(rect)
  })

  it("locates no range in a single column", () => {
    expect(
      locate(withXs([0]), { kind: "range", pos, from: iso(0), to: iso(1) })
    ).toBeNull()
  })

  it.each<[string, HeatmapAnchorLayout, Anchor, boolean]>([
    [
      "a cell after the last column",
      layout,
      { kind: "heat_cell", pos, from: iso(300_000) },
      true,
    ],
    [
      "a cell inside",
      layout,
      { kind: "heat_cell", pos, from: iso(60_000) },
      false,
    ],
    [
      "a range before the first column",
      layout,
      { kind: "range", pos, from: iso(-200_000), to: iso(-100_000) },
      true,
    ],
    [
      "a range across the columns",
      layout,
      { kind: "range", pos, from: iso(-200_000), to: iso(10_000) },
      false,
    ],
    ["a series", layout, { kind: "series", pos }, false],
    [
      "a cell after a single column",
      withXs([0]),
      { kind: "heat_cell", pos, from: iso(1) },
      true,
    ],
    [
      "a cell without columns",
      withXs([]),
      { kind: "heat_cell", pos, from: iso(1) },
      false,
    ],
  ])("tells whether %s is hidden", (_name, at, anchor, hidden) => {
    expect(hides(at, anchor)).toBe(hidden)
  })
})
