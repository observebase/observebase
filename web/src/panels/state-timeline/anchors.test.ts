import { describe, expect, it } from "vitest"

import type { Anchor } from "../anchors"
import {
  hides,
  hitTest,
  locate,
  rangeTest,
  type TimelineAnchorLayout,
} from "./anchors"

const segment = (from: number, to: number, text: string) => ({
  from,
  to,
  text,
  color: "var(--series-1)",
  value: 1,
})

const layout: TimelineAnchorLayout = {
  body: { width: 220, height: 120 },
  plot: { x: 10, y: 10, width: 200, height: 100 },
  range: { from: 0, to: 100_000 },
  rowHeight: 50,
  rows: [
    {
      name: "api",
      segments: [segment(0, 50_000, "ok"), segment(60_000, 100_000, "")],
    },
    { name: "db", segments: [] },
  ],
}

const iso = (ms: number) => new Date(ms).toISOString()
const pos = { x: 0, y: 0 }

describe("state timeline anchors", () => {
  it.each<[string, { x: number; y: number }, Partial<Anchor> | null]>([
    [
      "a state with its text",
      { x: 60, y: 30 },
      {
        kind: "point",
        from: iso(25_000),
        series: { name: "api" },
        shown: "ok",
      },
    ],
    [
      "a state without text",
      { x: 160, y: 30 },
      { kind: "point", from: iso(75_000), series: { name: "api" } },
    ],
    [
      "a gap between states",
      { x: 124, y: 30 },
      { kind: "series", series: { name: "api" } },
    ],
    [
      "a row without states",
      { x: 60, y: 80 },
      { kind: "series", series: { name: "db" } },
    ],
    ["nothing outside the plot", { x: 5, y: 5 }, null],
  ])("hit-tests %s", (_name, point, expected) => {
    const hit = hitTest(layout, point)
    if (expected === null) expect(hit).toBeNull()
    else expect(hit).toEqual(expect.objectContaining(expected))
    if (expected?.shown === undefined) expect(hit?.shown).toBeUndefined()
  })

  it.each<[string, Partial<TimelineAnchorLayout>]>([
    ["an empty time range", { range: { from: 5, to: 5 } }],
    ["rows without height", { rowHeight: 0 }],
    ["a point below the last row", { rowHeight: 20 }],
  ])("hit-tests nothing for %s", (_name, change) => {
    expect(hitTest({ ...layout, ...change }, { x: 60, y: 105 })).toBeNull()
  })

  it("tests a range either way round", () => {
    const range = { kind: "range", from: iso(25_000), to: iso(75_000) }
    expect(rangeTest(layout, { x: 60, y: 50 }, { x: 160, y: 50 })).toEqual(
      expect.objectContaining(range)
    )
    expect(rangeTest(layout, { x: 160, y: 50 }, { x: 60, y: 50 })).toEqual(
      expect.objectContaining(range)
    )
    expect(rangeTest(layout, { x: 0, y: 0 }, { x: 60, y: 50 })).toBeNull()
    expect(
      rangeTest(
        { ...layout, range: { from: 1, to: 0 } },
        { x: 60, y: 50 },
        { x: 160, y: 50 }
      )
    ).toBeNull()
  })

  it.each<[string, Anchor, object | null]>([
    [
      "a state",
      { kind: "point", pos, from: iso(25_000), series: { name: "api" } },
      { x: 10, y: 10, width: 100, height: 50 },
    ],
    [
      "a time between states",
      { kind: "point", pos, from: iso(55_000), series: { name: "api" } },
      null,
    ],
    [
      "a point without a time",
      { kind: "point", pos, series: { name: "api" } },
      null,
    ],
    [
      "a row",
      { kind: "series", pos, series: { name: "db" } },
      { x: 10, y: 60, width: 200, height: 50 },
    ],
    ["an unknown row", { kind: "series", pos, series: { name: "web" } }, null],
    [
      "a range clipped to the plot",
      { kind: "range", pos, from: iso(-50_000), to: iso(50_000) },
      { x: 10, y: 10, width: 100, height: 100 },
    ],
    [
      "a range that ends before it starts",
      { kind: "range", pos, from: iso(80_000), to: iso(20_000) },
      null,
    ],
    ["a time", { kind: "time", pos, from: iso(0) }, null],
  ])("locates %s", (_name, anchor, rect) => {
    const found = locate(layout, anchor)
    if (rect === null) expect(found).toBeNull()
    else expect(found).toEqual(rect)
  })

  it.each<[string, Anchor, boolean]>([
    [
      "a state after the window",
      { kind: "point", pos, from: iso(200_000) },
      true,
    ],
    [
      "a state inside the window",
      { kind: "point", pos, from: iso(50_000) },
      false,
    ],
    [
      "a range before the window",
      { kind: "range", pos, from: iso(-20_000), to: iso(-10_000) },
      true,
    ],
    [
      "a range across the window",
      { kind: "range", pos, from: iso(-20_000), to: iso(10_000) },
      false,
    ],
    ["a row", { kind: "series", pos, series: { name: "api" } }, false],
  ])("tells whether %s is hidden", (_name, anchor, hidden) => {
    expect(hides(layout, anchor)).toBe(hidden)
  })
})
