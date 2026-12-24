import { describe, expect, it } from "vitest"

import type { WireFrame } from "@/dashboards/queries"
import { dataPanel, frame, num } from "@/test/panel-frames"

import { createFieldResolver } from "../field-config"
import { must } from "../must"
import { prepareFrames } from "../transforms"
import {
  axisTicks,
  pointsAtX,
  pointSummary,
  tooltipHits,
  xyData,
  xyModel,
  xyOptions,
} from "./xy-model"

const pairs = frame([
  num("x", [1, 2, 3]),
  num("y", [10, 20, 30]),
  num("z", [5, 6, 7]),
])

function modelOf(
  display: Record<string, unknown>,
  props: Record<string, unknown> = {},
  frames: WireFrame[] = [pairs]
) {
  const panel = dataPanel("xychart", { display, ...props })
  return xyModel(
    xyData(prepareFrames(panel, frames), createFieldResolver(panel), display)
  )
}

describe("xy options", () => {
  it("falls back to fixed sizes when the display holds no numbers", () => {
    expect(
      xyOptions({
        pointSize: "big",
        pointSizeMin: "small",
        pointSizeMax: null,
        tooltipSort: "asc",
      })
    ).toEqual(
      expect.objectContaining({
        pointSize: 5,
        pointSizeMin: 1,
        pointSizeMax: 1,
        tooltipSort: "asc",
      })
    )
  })
})

describe("xy data", () => {
  it("treats a mapping that is not an object as the automatic one", () => {
    expect(modelOf({ series: ["oops"] }).series.map((s) => s.yName)).toEqual([
      "y",
      "z",
    ])
  })

  it("matches an unnamed frame against a frame pattern as empty", () => {
    expect(modelOf({ series: [{ frame: "/^$/" }] }).series).toHaveLength(2)
  })

  it("skips frames without the mapped x field", () => {
    const model = modelOf({ series: [{ x: "missing" }] })
    expect(model.series).toEqual([])
    expect(model.reason).not.toBeNull()
  })

  it("skips rows where x or y is not a number", () => {
    const model = modelOf({ series: [{ x: "x", y: "y" }] }, {}, [
      frame([num("x", [1, null, 3]), num("y", [10, 20, null])]),
    ])
    expect(model.series[0]?.points.map((point) => point[0])).toEqual([1])
  })

  it("leaves hidden fields out and draws a fixed color", () => {
    const model = modelOf(
      {},
      {
        overrides: [
          { match: { field: "z" }, hidden: true },
          { match: { field: "y" }, color: "#ff0000" },
        ],
      }
    )
    expect(model.series.map((s) => [s.yName, s.color])).toEqual([
      ["y", "#ff0000"],
    ])
  })

  it("colors points by y thresholds, keeping the series color where none applies", () => {
    const thresholded = modelOf(
      { series: [{ x: "x", y: "y" }] },
      { thresholds: [{ color: "ok" }, { value: 25, color: "critical" }] }
    )
    expect(thresholded.series[0]?.points.map((point) => point[2])).toEqual([
      "var(--threshold-ok)",
      "var(--threshold-ok)",
      "var(--threshold-critical)",
    ])
    const mapped = modelOf(
      { series: [{ x: "x", y: "y" }] },
      {
        mappings: [{ type: "value", options: { "10": { text: "ten" } } }],
      }
    )
    expect(mapped.series[0]?.points.map((point) => point[2])).toEqual([
      "var(--series-1)",
      "var(--series-1)",
      "var(--series-1)",
    ])
  })

  it("sizes points by a fixed size when the size field has no values", () => {
    const model = modelOf({ series: [{ x: "x", y: "y", size: "s" }] }, {}, [
      frame([num("x", [1, 2]), num("y", [3, 4]), num("s", [null, null])]),
    ])
    expect(model.series[0]?.points.map((point) => point[3])).toEqual([5, 5])
  })
})

describe("xy model", () => {
  it("pads a flat range by its own size, or by one at zero", () => {
    const flat = modelOf({ series: [{ x: "x", y: "y" }] }, {}, [
      frame([num("x", [5, 5]), num("y", [0, 0])]),
    ])
    expect(flat.x.range).toEqual({ min: 4.75, max: 5.25 })
    expect(flat.y.range).toEqual({ min: -0.05, max: 0.05 })
  })

  it("keeps every point on a log scale when all are positive and uses a default range when none are", () => {
    const positive = modelOf({ series: [{ x: "x", y: "y" }] }, { scale: "log" })
    expect(positive.series[0]?.points).toHaveLength(3)
    const none = modelOf({ series: [{ x: "x", y: "y" }] }, { scale: "log" }, [
      frame([num("x", [-1, 0]), num("y", [-2, -3])]),
    ])
    expect(none.y.range).toEqual({ min: 1, max: 10 })
    expect(pointsAtX(none, 0)).toEqual([])
  })

  it("widens an axis to every series' own limits", () => {
    const model = modelOf(
      {},
      {
        overrides: [{ match: { field: "z" }, min: -100, max: 900 }],
      }
    )
    expect(model.y.range.min).toBe(-100)
    expect(model.y.range.max).toBe(900)
  })

  it("leaves series hidden from the tooltip out of its rows", () => {
    const model = modelOf(
      {},
      { overrides: [{ match: { field: "z" }, hideInTooltip: true }] }
    )
    expect(
      tooltipHits(model, pointsAtX(model, 2), {
        tooltipSort: "none",
        tooltipHideZeros: false,
      }).map((hit) => must(model.series[hit.series]).yName)
    ).toEqual(["y"])
  })

  it("summarizes nothing for a point that is not there", () => {
    const model = modelOf({})
    expect(pointSummary(model, { series: 0, index: 9 })).toBeNull()
    expect(pointSummary(model, { series: 0, index: 0 })).toEqual({
      x: "1",
      y: "10",
      extras: [],
    })
  })

  it.each([
    [{ min: 0, max: 1 }, 1, ["0", "1"]],
    [{ min: 0, max: 7 }, 1, ["0"]],
  ])("ticks %o into %i step", (range, count, texts) => {
    expect(axisTicks(range, undefined, count).map(({ text }) => text)).toEqual(
      texts
    )
  })

  it("ticks a symlog axis", () => {
    expect(
      axisTicks({ min: -100, max: 100 }, undefined, 5, {
        kind: "symlog",
        logBase: 10,
        linearThreshold: 1,
      }).length
    ).toBeGreaterThan(2)
  })
})
