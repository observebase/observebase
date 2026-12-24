import { describe, expect, it } from "vitest"

import type { Anchor } from "../anchors"
import { hides, hitTest, locate, type PieAnchorLayout } from "./anchors"

const pie: PieAnchorLayout = {
  body: { width: 200, height: 200 },
  center: { x: 100, y: 100 },
  outer: 50,
  inner: 0,
  slices: [
    { name: "api", text: "60%", startAngle: 0, endAngle: Math.PI },
    { name: "web", text: "25%", startAngle: Math.PI, endAngle: Math.PI * 1.5 },
  ],
  hidden: ["db"],
}

const donut = { ...pie, inner: 20 }
const pos = { x: 0, y: 0 }

describe("pie anchors", () => {
  it.each<
    [string, PieAnchorLayout, { x: number; y: number }, Partial<Anchor> | null]
  >([
    [
      "the slice at the top",
      pie,
      { x: 100, y: 60 },
      { kind: "slice", category: "api", shown: "60%", pos: { x: 0.5, y: 0.3 } },
    ],
    ["the slice on the right", pie, { x: 140, y: 100 }, { category: "api" }],
    [
      "the slice at the bottom left",
      pie,
      { x: 70, y: 120 },
      { category: "web" },
    ],
    ["no slice where none is drawn", pie, { x: 70, y: 80 }, null],
    ["nothing outside the pie", pie, { x: 190, y: 100 }, null],
    ["nothing in a donut's hole", donut, { x: 100, y: 100 }, null],
  ])("hit-tests %s", (_name, layout, point, expected) => {
    const hit = hitTest(layout, point)
    if (expected === null) expect(hit).toBeNull()
    else expect(hit).toEqual(expect.objectContaining(expected))
  })

  it.each<
    [
      string,
      PieAnchorLayout,
      Anchor,
      { x: number; y: number; width: number; height: number } | null,
    ]
  >([
    [
      "a half pie with its centre",
      pie,
      { kind: "slice", pos, category: "api" },
      { x: 100, y: 50, width: 50, height: 100 },
    ],
    [
      "a quarter of a donut without its centre",
      donut,
      { kind: "slice", pos, category: "web" },
      { x: 50, y: 100, width: 50, height: 50 },
    ],
    ["an unknown slice", pie, { kind: "slice", pos, category: "db" }, null],
    ["another kind", pie, { kind: "series", pos }, null],
  ])("locates %s", (_name, layout, anchor, rect) => {
    const found = locate(layout, anchor)
    if (rect === null) expect(found).toBeNull()
    else
      expect(found).toEqual(
        Object.fromEntries(
          Object.entries(rect).map(([key, value]) => [
            key,
            expect.closeTo(value),
          ])
        )
      )
  })

  it.each<[string, Anchor, boolean]>([
    ["a slice the legend hid", { kind: "slice", pos, category: "db" }, true],
    ["a drawn slice", { kind: "slice", pos, category: "api" }, false],
    ["an unknown slice", { kind: "slice", pos, category: "x" }, false],
    ["another kind", { kind: "series", pos }, false],
  ])("tells whether %s is hidden", (_name, anchor, hidden) => {
    expect(hides(pie, anchor)).toBe(hidden)
  })
})
