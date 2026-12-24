import { describe, expect, it } from "vitest"

import { dataPanel, frame, num, str } from "@/test/panel-frames"

import { createFieldResolver } from "../field-config"
import { prepareFrames } from "../transforms"
import { linearScale } from "../value-axis"
import { hitTest, locate, type BarAnchorLayout } from "./anchors"
import { barchartModel, barSource, type Layout } from "./barchart-model"

function anchorLayout(props: Record<string, unknown> = {}): BarAnchorLayout {
  const display = {}
  const panel = dataPanel("barchart", { display, ...props })
  const model = barchartModel(
    barSource(
      panel,
      prepareFrames(panel, [
        frame([str("h", ["a", "b"]), num("v", [5, null]), num("w", [5, 5])]),
      ]),
      createFieldResolver(panel),
      display,
      "UTC"
    ),
    display,
    { width: 1, height: 1 }
  )
  const layout: Layout = {
    orientation: "vertical",
    plot: { width: 200, height: 100 },
    min: 0,
    max: 10,
    scale: linearScale,
    count: 2,
    slotCount: 2,
    groupWidth: 1,
    barWidth: 1,
  }
  return {
    body: { width: 220, height: 120 },
    origin: { x: 10, y: 10 },
    layout,
    model,
  }
}

const pos = { x: 0, y: 0 }

describe("bar chart anchors", () => {
  it.each([
    ["left of the plot", { x: 5, y: 50 }],
    ["above the plot", { x: 50, y: 5 }],
    ["right of the plot", { x: 215, y: 50 }],
    ["below the plot", { x: 50, y: 115 }],
  ])("hit-tests nothing %s", (_name, point) => {
    expect(hitTest(anchorLayout(), point)).toBeNull()
  })

  it("hit-tests nothing on an empty or flat plot", () => {
    const flat = anchorLayout()
    expect(
      hitTest(
        { ...flat, layout: { ...flat.layout, count: 0 } },
        { x: 50, y: 50 }
      )
    ).toBeNull()
    expect(
      hitTest(
        {
          ...flat,
          layout: { ...flat.layout, plot: { width: 200, height: 0 } },
        },
        { x: 50, y: 0 }
      )
    ).toBeNull()
  })

  it("hit-tests a bar, a stacked segment and the band around them", () => {
    expect(hitTest(anchorLayout(), { x: 35, y: 100 })).toMatchObject({
      kind: "bar",
      category: "a",
      series: { name: "v" },
    })
    expect(
      hitTest(anchorLayout({ stack: "normal" }), { x: 35, y: 100 })
    ).toMatchObject({ kind: "segment", category: "a" })
    expect(hitTest(anchorLayout(), { x: 35, y: 20 })).toEqual(
      expect.objectContaining({ kind: "bar", category: "a" })
    )
    expect(hitTest(anchorLayout(), { x: 35, y: 20 })).not.toHaveProperty(
      "series"
    )
  })

  it("hit-tests nothing when the category is gone from the model", () => {
    const layout = anchorLayout()
    expect(
      hitTest(
        { ...layout, model: { ...layout.model, categories: [] } },
        {
          x: 35,
          y: 100,
        }
      )
    ).toBeNull()
  })

  it.each([
    ["a row anchor", { kind: "row", pos }, null],
    ["an unknown category", { kind: "bar", pos, category: "z" }, null],
    [
      "a category band",
      { kind: "bar", pos, category: "b" },
      { x: 110, y: 10, width: 100, height: 100 },
    ],
    [
      "a bar",
      { kind: "segment", pos, category: "a", series: { name: "w" } },
      { x: 60, y: 60, width: 50, height: 50 },
    ],
    [
      "a bar of an unknown series",
      { kind: "bar", pos, category: "a", series: { name: "z" } },
      null,
    ],
    [
      "a bar without a value",
      { kind: "bar", pos, category: "b", series: { name: "v" } },
      null,
    ],
  ] as const)("locates %s", (_name, anchor, rect) => {
    expect(locate(anchorLayout(), anchor)).toEqual(rect)
  })

  it("locates nothing past the categories the layout draws", () => {
    const layout = anchorLayout()
    expect(
      locate(
        { ...layout, layout: { ...layout.layout, count: 1 } },
        { kind: "bar", pos, category: "b" }
      )
    ).toBeNull()
  })
})
