import { describe, expect, it } from "vitest"

import type { WireFrame } from "@/dashboards/queries"
import { dataPanel, frame, num } from "@/test/panel-frames"

import { createFieldResolver } from "../field-config"
import { prepareFrames } from "../transforms"
import {
  bucketIndex,
  bucketsOf,
  histogramEntries,
  histogramModel,
  histogramOptions,
  labelStride,
  tooltipSeries,
  valueTicks,
} from "./histogram-model"

function entriesOf(
  frames: WireFrame[],
  props: Record<string, unknown> = {},
  combine = false
) {
  const panel = dataPanel("histogram", props)
  return histogramEntries(
    prepareFrames(panel, frames),
    createFieldResolver(panel),
    combine
  )
}

const two = frame([num("a", [1, 2, 3, 4]), num("b", [2, 2, 8, 9])])

describe("histogram options", () => {
  it("keeps a legend width", () => {
    expect(histogramOptions({ legendWidth: 200 }).legendWidth).toBe(200)
    expect(histogramOptions({})).not.toHaveProperty("legendWidth")
  })
})

describe("histogram entries", () => {
  it("leaves hidden fields out and reads color, fill and line width", () => {
    const entries = entriesOf([two], {
      overrides: [
        { match: { field: "a" }, hidden: true },
        { match: { field: "b" }, color: "#00ff00", fill: 40, lineWidth: 3 },
      ],
    })
    expect(entries).toHaveLength(1)
    expect(entries[0]).toMatchObject({
      color: "#00ff00",
      fillOpacity: 0.4,
      borderWidth: 3,
    })
  })

  it("combines nothing when there are no number fields", () => {
    expect(entriesOf([frame([])], {}, true)).toEqual([])
  })
})

describe("histogram model", () => {
  it("draws an empty model when nothing has values", () => {
    const model = histogramModel(entriesOf([frame([num("a", [])])]), {})
    expect(model.edges).toEqual([])
    expect(model.series[0]?.counts).toEqual([])
    expect(histogramModel([], {}).axis.color).toBeNull()
  })

  it("colors the axis like the first shown series, or the first at all", () => {
    const entries = entriesOf([two], { axisColor: "series" })
    expect(histogramModel(entries, {}).axis.color).toBe("var(--series-1)")
    expect(
      histogramModel(entries, {}, new Set(entries.map(({ key }) => key))).axis
        .color
    ).toBe("var(--series-1)")
  })

  it("overlays unstacked series and stacks percent to a hundred", () => {
    const entries = entriesOf([two])
    const overlay = histogramModel(entries, { stack: "none", bucketCount: 2 })
    expect(overlay.series.map(({ fillOpacity }) => fillOpacity)).toEqual([
      0.7, 0.7,
    ])
    expect(overlay.bars[1]).toEqual([
      { start: 0, end: 2 },
      { start: 0, end: 2 },
    ])
    const percent = histogramModel(entries, {
      stack: "percent",
      bucketCount: 2,
    })
    expect(percent.max).toBe(100)
    expect(percent.bars[1]?.[1]).toEqual({ start: 0, end: 100 })
    expect(percent.bars[1]?.[0]?.start).toBeCloseTo(66.667, 2)
    const gap = histogramModel(entriesOf([frame([num("a", [1, 9])])]), {
      stack: "percent",
      bucketCount: 3,
    })
    expect(gap.bars[0]?.[1]).toEqual({ start: 0, end: 0 })
  })

  it("puts every value in one bucket when they are all equal", () => {
    const model = histogramModel(entriesOf([frame([num("a", [5, 5])])]), {})
    expect(model.edges).toEqual([5, 5])
    expect(model.series[0]?.counts).toEqual([2])
  })

  it("keeps a one-wide axis when the configured range is flat", () => {
    const model = histogramModel(
      entriesOf([frame([num("a", [1, 2])])], { min: 0, max: 0 }),
      {}
    )
    expect([model.min, model.max]).toEqual([0, 1])
  })
})

describe("buckets", () => {
  it("aligns buckets to an offset when only a count is given", () => {
    expect(bucketsOf(0, 10, { bucketCount: 4, bucketOffset: 1 })).toEqual({
      start: -1.5,
      size: 2.5,
      count: 5,
    })
  })

  it("widens fixed buckets until there are at most a thousand", () => {
    expect(bucketsOf(0, 5000, { bucketSize: 1 })).toEqual({
      start: 0,
      size: 5,
      count: 1000,
    })
  })

  it("falls back to equal buckets when a size cannot place them", () => {
    expect(bucketsOf(1, 2, { bucketSize: 5e-324 })).toMatchObject({
      start: 1,
      count: 1000,
      end: 2,
    })
  })

  it("puts every value in the first bucket when buckets have no width", () => {
    expect(bucketIndex(9, { start: 5, size: 0, count: 1 })).toBe(0)
  })
})

describe("histogram ticks and tooltips", () => {
  const linear = {
    kind: "linear" as const,
    logBase: 10 as const,
    linearThreshold: 1,
  }

  it("ticks counts below zero as well as above", () => {
    expect(
      valueTicks({ scale: linear, min: -4, max: 4, stack: "normal" }, 4)
    ).toEqual({ min: -4, max: 4, ticks: [-4, -3, -2, -1, 0, 1, 2, 3, 4] })
  })

  it.each(["log", "symlog"] as const)("ticks a %s count axis", (kind) => {
    const ticks = valueTicks(
      { scale: { ...linear, kind }, min: 1, max: 1000, stack: "normal" },
      4
    )
    expect(ticks.min).toBe(1)
    expect(ticks.max).toBe(1000)
    expect(ticks.ticks.length).toBeGreaterThan(1)
  })

  it("lists only the hovered series for a single tooltip and skips missing buckets", () => {
    const model = histogramModel(entriesOf([two]), { bucketCount: 2 })
    const [a, b] = model.series
    const options = {
      tooltip: "single" as const,
      tooltipSort: "none" as const,
      tooltipHideZeros: false,
    }
    expect(
      tooltipSeries(model, { index: 0, series: b?.key ?? null }, options).rows
    ).toEqual([{ index: 1, value: 2 }])
    expect(
      tooltipSeries(model, { index: 5, series: a?.key ?? null }, options)
    ).toEqual({ rows: [], total: 0 })
  })

  it("labels every edge when there are too few or no room", () => {
    expect(labelStride(1, 100, 10)).toBe(1)
    expect(labelStride(5, 0, 10)).toBe(1)
    expect(labelStride(11, 100, 25)).toBe(3)
  })
})
