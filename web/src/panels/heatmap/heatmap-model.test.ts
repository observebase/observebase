import { describe, expect, it } from "vitest"

import type { WireFrame } from "@/dashboards/queries"
import type { DataPanel } from "@/spec"
import {
  dataPanel,
  frame,
  num,
  series,
  t0,
  time,
  times,
} from "@/test/panel-frames"

import { createFieldResolver } from "../field-config"
import { prepareFrames } from "../transforms"
import {
  alignOnTime,
  bucketSpec,
  calculatedModel,
  cellBox,
  cellCenter,
  cellPaint,
  cellText,
  columnAt,
  heatmapLook,
  formatCounts,
  heatmapModel,
  insetCell,
  isHeatmapKey,
  labelFits,
  legendDescription,
  legendScale,
  logBaseOf,
  stepCell,
  visibleCell,
  type Calculation,
  type HeatmapModel,
} from "./heatmap-model"

function modelOf(
  wire: WireFrame[],
  display: Record<string, unknown> = {},
  extra: Partial<DataPanel> = {}
): HeatmapModel {
  const panel = dataPanel("heatmap", { display, ...extra })
  return heatmapModel(
    prepareFrames(panel, wire),
    createFieldResolver(panel),
    display,
    panel.queries
  )
}

const labelling = { unit: undefined, decimals: undefined }

function calculation(extra: Partial<Calculation> = {}): Calculation {
  return {
    x: null,
    y: null,
    xScale: "linear",
    xBase: 2,
    scale: "linear",
    base: 2,
    ...extra,
  }
}

function model(extra: Partial<HeatmapModel> = {}): HeatmapModel {
  return {
    mode: "buckets",
    xs: [0, 10, 20],
    rows: [
      { label: "1", range: "0 - 1" },
      { label: "2", range: "1 - 2" },
    ],
    cells: [
      [1, null, 3],
      [4, 5, 6],
    ],
    min: 1,
    max: 6,
    unit: undefined,
    reversed: false,
    ...extra,
  }
}

describe("bucket spec", () => {
  it.each<[unknown, ReturnType<typeof bucketSpec>]>([
    ["size", null],
    [{ mode: "width" }, null],
    [
      { mode: "size", value: 5 },
      { mode: "size", value: 5 },
    ],
    [
      { mode: "count", value: 0 },
      { mode: "count", value: null },
    ],
    [
      { mode: "count", value: Infinity },
      { mode: "count", value: null },
    ],
    [
      { mode: "count", value: "4" },
      { mode: "count", value: null },
    ],
  ])("reads %j as %j", (raw, expected) => {
    expect(bucketSpec(raw)).toEqual(expected)
  })
})

describe("log base", () => {
  it.each([
    [10, 10],
    [2, 2],
    [3, 2],
    ["10", 2],
  ])("reads %j as base %d", (raw, base) => {
    expect(logBaseOf(raw)).toBe(base)
  })
})

describe("aligning series on time", () => {
  it("skips frames without a time field, rows without a number and stamps that are not numbers", () => {
    const panel = dataPanel("heatmap")
    const frames = prepareFrames(panel, [
      frame([num("orphan", [1, 2])]),
      frame([time([t0, Number.NaN, t0 + 2000]), num("v", [1, 2, null])]),
    ])
    const { xs, series: aligned } = alignOnTime(frames)
    expect(xs).toEqual([t0, t0 + 2000])
    expect(aligned.map((s) => s.values)).toEqual([[1, null]])
  })
})

describe("calculated model", () => {
  const entries = [{ values: [1, 2, null, 4] }, { values: [2, 2, 3, null] }]
  const xs = [0, 1000, 2000, 3000]

  it("returns no rows when no series has a number", () => {
    expect(
      calculatedModel([{ values: [null] }], [0], labelling, calculation())
    ).toEqual({ rows: [], cells: [], xs: [0] })
  })

  it("counts each distinct value in its own row on an ordinal scale", () => {
    const result = calculatedModel(
      entries,
      xs,
      labelling,
      calculation({ scale: "ordinal" })
    )
    expect(result.rows.map((row) => row.label)).toEqual(["1", "2", "4", "3"])
    expect(result.cells).toEqual([
      [1, 0, 0, 0],
      [1, 2, 0, 0],
      [0, 0, 0, 1],
      [0, 0, 1, 0],
    ])
  })

  it("puts every value in one row when they are all equal", () => {
    const result = calculatedModel(
      [{ values: [5, 5] }],
      [0, 1000],
      labelling,
      calculation()
    )
    expect(result.cells.flat().reduce<number>((a, b) => a + (b ?? 0), 0)).toBe(
      2
    )
    expect(result.cells[0]).toEqual([1, 1])
  })

  it.each<[string, Partial<Calculation>, number]>([
    ["a fixed row size", { y: { mode: "size", value: 1 } }, 3],
    ["a nice row size", { y: { mode: "size", value: null } }, 15],
    ["a row count", { y: { mode: "count", value: 2 } }, 2],
    ["a log scale over values above zero", { scale: "log" }, 16],
    ["a symlog scale", { scale: "symlog", base: 10 }, 16],
  ])("splits rows by %s", (_, extra, rows) => {
    const result = calculatedModel(entries, xs, labelling, calculation(extra))
    expect(result.rows).toHaveLength(rows)
    expect(result.cells.flat().reduce<number>((a, b) => a + (b ?? 0), 0)).toBe(
      6
    )
  })

  it("falls back to a linear scale when a log scale meets a value at or below zero", () => {
    const result = calculatedModel(
      [{ values: [0, 4] }],
      [0, 1000],
      labelling,
      calculation({ scale: "log", y: { mode: "count", value: 4 } })
    )
    expect(result.rows.map((row) => row.from)).toEqual([0, 1, 2, 3])
  })

  it.each<[string, Partial<Calculation>, number[], number[]]>([
    [
      "keeps each sample its own column without a spec",
      {},
      [0, 1000, 2000, 3000],
      [0, 1000, 2000, 3000],
    ],
    [
      "keeps each sample its own column when a count has no value",
      { x: { mode: "count", value: null } },
      [0, 1000, 2000, 3000],
      [0, 1000, 2000, 3000],
    ],
    [
      "groups samples into a count of columns",
      { x: { mode: "count", value: 2 } },
      [0, 1000, 2000, 3000],
      [0, 1500],
    ],
    [
      "groups samples into columns of a size in seconds",
      { x: { mode: "size", value: 2 } },
      [0, 1000, 2000, 3000],
      [0, 2000],
    ],
    [
      "groups samples by their own step when a size has no value",
      { x: { mode: "size", value: null } },
      [0, 1000, 2000, 3000],
      [0, 1000, 2000, 3000],
    ],
    [
      "groups samples on a log time scale",
      { xScale: "log", x: { mode: "count", value: 2 } },
      [1000, 2000, 3000, 4000],
      [1000, 2000],
    ],
  ])("%s", (_, extra, times, columns) => {
    const result = calculatedModel(
      [{ values: [1, 2, 3, 4] }],
      times,
      labelling,
      calculation(extra)
    )
    expect(result.xs).toEqual(columns)
  })

  it.each<[string, Partial<Calculation>]>([
    ["a count", { x: { mode: "count", value: 3 } }],
    ["a log scale", { xScale: "log" }],
  ])("puts samples at one time into one column with %s", (_, extra) => {
    const result = calculatedModel(
      [{ values: [1, 2] }],
      [5000, 5000],
      labelling,
      calculation(extra)
    )
    expect(result.xs).toEqual([5000])
    expect(result.cells.flat().reduce<number>((a, b) => a + (b ?? 0), 0)).toBe(
      2
    )
  })

  it("uses one row of size one when every value is equal and no size is set", () => {
    const result = calculatedModel(
      [{ values: [5, 5] }],
      [0, 1000],
      labelling,
      calculation({ y: { mode: "size", value: null } })
    )
    expect(result.rows.map((row) => [row.from, row.to])).toEqual([[5, 6]])
  })

  it("uses one second as the step of a single sample", () => {
    const result = calculatedModel(
      [{ values: [1] }],
      [4500],
      labelling,
      calculation({ x: { mode: "size", value: null } })
    )
    expect(result.xs).toEqual([4000])
  })
})

describe("heatmap model", () => {
  const le = (bound: string, values: (number | null)[]) =>
    series({ le: bound }, values, { name: "bucket" })

  it("reads counted cells from xMin, yMin, yMax and count columns", () => {
    const result = modelOf(
      [
        {
          ref: "A",
          fields: [
            {
              name: "xMin",
              type: "time",
              values: [t0, t0, t0 + 1000, t0, null],
            },
            { name: "yMin", type: "number", values: [0, 10, 0, 0, 0] },
            { name: "yMax", type: "number", values: [10, 20, 10, 10, 10] },
            { name: "count", type: "number", values: [3, 4, 5, 2, 9] },
          ],
        },
      ],
      { yUnit: "ms", yDecimals: 0 }
    )
    expect(result.mode).toBe("calculated")
    expect(result.xs).toEqual([t0, t0 + 1000])
    expect(result.rows.map((row) => row.range)).toEqual([
      "0 ms - 10 ms",
      "10 ms - 20 ms",
    ])
    expect(result.cells).toEqual([
      [5, 5],
      [4, 0],
    ])
  })

  it("labels counted cells whose bounds are equal by the one bound", () => {
    const result = modelOf([
      {
        ref: "A",
        fields: [
          { name: "xMin", type: "time", values: [t0, t0] },
          { name: "yMin", type: "number", values: [2, 1] },
          { name: "yMax", type: "number", values: [2, 1] },
          { name: "count", type: "number", values: [1, 1] },
        ],
      },
    ])
    expect(result.rows.map((row) => row.range)).toEqual(["2", "1"])
    expect(result.unit).toBeUndefined()
  })

  it.each<[string, WireFrame]>([
    [
      "has no count",
      {
        ref: "A",
        fields: [
          { name: "xMin", type: "time", values: [t0] },
          { name: "yMin", type: "number", values: [0] },
          { name: "yMax", type: "number", values: [1] },
        ],
      },
    ],
    [
      "has no yMax",
      {
        ref: "A",
        fields: [
          { name: "xMin", type: "time", values: [t0] },
          { name: "yMin", type: "number", values: [0] },
          { name: "count", type: "number", values: [1] },
        ],
      },
    ],
    [
      "has no yMin",
      {
        ref: "A",
        fields: [
          { name: "xMin", type: "time", values: [t0] },
          { name: "yMax", type: "number", values: [0] },
          { name: "count", type: "number", values: [1] },
        ],
      },
    ],
  ])("reads a frame that %s as series", (_, wire) => {
    expect(modelOf([wire]).mode).toBe("ordinal")
  })

  it("de-accumulates cumulative le buckets of a heatmap query", () => {
    const result = modelOf(
      [le("1", [1, null]), le("2", [3, 4]), le("+Inf", [6, 4])],
      {},
      { queries: [{ query: "q", format: "heatmap" }] }
    )
    expect(result.mode).toBe("buckets")
    expect(result.rows.map((row) => row.range)).toEqual([
      "0 - 1",
      "1 - 2",
      "2 - +Inf",
    ])
    expect(result.cells).toEqual([
      [1, null],
      [2, 4],
      [3, 0],
    ])
  })

  it("labels a first bucket at or below zero as up to its bound", () => {
    const result = modelOf([le("-1", [1]), le("1", [2])])
    expect(result.rows.map((row) => row.range)).toEqual(["up to -1", "-1 - 1"])
  })

  it("sums series that share a bound", () => {
    const result = modelOf([
      le("1", [1, null, null]),
      le("1", [2, 5, null]),
      le("1", [null, null, null]),
    ])
    expect(result.cells).toEqual([[3, 5, null]])
  })

  it("reads bounds from series names for an le layout", () => {
    const result = modelOf(
      [
        frame([time(times(2)), num("10", [1, 2])]),
        frame([time(times(2)), num("20", [3, 4])]),
      ],
      { rowsLayout: "le" }
    )
    expect(result.mode).toBe("buckets")
    expect(result.rows.map((row) => row.to)).toEqual([10, 20])
  })

  it("reads lower bounds from a ge layout and de-accumulates from above", () => {
    const result = modelOf(
      [
        frame([time(times(1)), num("0", [5])]),
        frame([time(times(1)), num("10", [2])]),
      ],
      { rowsLayout: "ge" },
      { queries: [{ query: "q", format: "heatmap" }] }
    )
    expect(result.rows.map((row) => row.range)).toEqual([
      "0 - 10",
      "10 and above",
    ])
    expect(result.cells).toEqual([[3], [2]])
  })

  it("keeps an empty ge bucket empty when de-accumulating", () => {
    const result = modelOf(
      [
        frame([time(times(1)), num("0", [null])]),
        frame([time(times(1)), num("10", [2])]),
      ],
      { rowsLayout: "ge" },
      { queries: [{ query: "q", format: "heatmap" }] }
    )
    expect(result.cells).toEqual([[null], [2]])
  })

  it("labels bucket bounds with the y unit over the series unit", () => {
    const result = modelOf([series({ le: "1" }, [1])], { yUnit: "s" })
    expect(result.rows[0]?.range).toBe("0 s - 1 s")
  })

  it("orders counted bands that share a lower bound by their upper bound", () => {
    const result = modelOf([
      {
        ref: "A",
        fields: [
          { name: "xMin", type: "time", values: [t0, t0] },
          { name: "yMin", type: "number", values: [0, 0] },
          { name: "yMax", type: "number", values: [10, 5] },
          { name: "count", type: "number", values: [1, 2] },
        ],
      },
    ])
    expect(result.rows.map((row) => row.to)).toEqual([5, 10])
  })

  it("keeps a ge layout cumulative without a heatmap query", () => {
    const result = modelOf(
      [
        frame([time(times(1)), num("0", [5])]),
        frame([time(times(1)), num("10", [2])]),
      ],
      { rowsLayout: "ge" }
    )
    expect(result.cells).toEqual([[5], [2]])
  })

  it.each<[string, Record<string, unknown>, WireFrame[]]>([
    [
      "the layout is unknown",
      { rowsLayout: "unknown" },
      [le("1", [1]), le("2", [2])],
    ],
    ["a series has no bound", {}, [le("1", [1]), series({ job: "api" }, [2])]],
    [
      "a series name is not a number",
      { rowsLayout: "le" },
      [frame([time(times(1)), num("high", [1])])],
    ],
  ])("draws one row per series when %s", (_, display, wire) => {
    expect(modelOf(wire, display).mode).toBe("ordinal")
  })

  it("keeps only the rows value field of each frame", () => {
    const result = modelOf(
      [
        frame([time(times(2)), num("p50", [1, 2]), num("p99", [3, 4])]),
        frame([time(times(2)), num("other", [5, 6])]),
      ],
      { rowsValue: "p99" }
    )
    expect(result.rows.map((row) => row.label)).toEqual(["p99", "other"])
  })

  it("leaves hidden series out", () => {
    const result = modelOf(
      [series({ job: "api" }, [1]), series({ job: "web" }, [2])],
      {},
      { overrides: [{ match: { seriesRegex: "/web/" }, hidden: true }] }
    )
    expect(result.cells).toEqual([[1]])
  })

  it("calculates rows on the y bucket scale and falls back to the y scale", () => {
    const wire = [series({ job: "api" }, [1, 2, 4, 8])]
    const scaled = modelOf(wire, { calculate: true, yScale: "log" })
    const linear = modelOf(wire, {
      calculate: true,
      yBuckets: { mode: "count", value: 2 },
    })
    expect(scaled.mode).toBe("calculated")
    expect(scaled.rows[1]?.from).toBeCloseTo(2 ** (3 / 16))
    expect(linear.rows.map((row) => row.from)).toEqual([1, 4.5])
  })

  it.each<[string, Record<string, unknown>, (number | undefined)[]]>([
    ["drops rows at or below yMin", { yMin: 1 }, [2, 3]],
    ["drops rows at or above yMax", { yMax: 2 }, [1, 2]],
    ["reverses rows", { yReverse: true }, [3, 2, 1]],
  ])("%s", (_, display, bounds) => {
    const result = modelOf(
      [
        series({ le: "1" }, [1]),
        series({ le: "2" }, [2]),
        series({ le: "3" }, [3]),
      ],
      display
    )
    expect(result.rows.map((row) => row.to)).toEqual(bounds)
    expect(result.reversed).toBe(display.yReverse === true)
  })

  it("reads the extent of shown cells only", () => {
    const wire = [series({ job: "api" }, [1, 5, 9])]
    expect(modelOf(wire, { hideBelow: 1, hideAbove: 9 })).toMatchObject({
      min: 5,
      max: 5,
    })
    expect(modelOf(wire, { hideBelow: 20 })).toMatchObject({ min: 0, max: 0 })
  })
})

describe("heatmap look", () => {
  const range = { min: 2, max: 8 }

  it("defaults to opacity with the first series color", () => {
    expect(heatmapLook({}, range)).toEqual({
      mode: "opacity",
      scheme: "blues",
      steps: null,
      exponential: false,
      exponent: 0.5,
      fill: "var(--series-1)",
      reverse: false,
      low: 0,
      high: 8,
      labelLow: 2,
      labelHigh: 8,
      gap: 0,
      radius: 0,
      hideBelow: 0,
      hideAbove: null,
      showValues: "never",
      legend: true,
      unit: undefined,
      decimals: undefined,
    })
  })

  it("reads every display option", () => {
    expect(
      heatmapLook(
        {
          colorMode: "scheme",
          colorScheme: "reds",
          colorSteps: 4,
          colorScale: "exponential",
          colorExponent: 2,
          colorFill: "red",
          colorReverse: true,
          colorMin: 1,
          colorMax: 9,
          cellGap: 2,
          cellRadius: 3,
          hideBelow: 1,
          hideAbove: 7,
          showValues: "always",
          legend: "hidden",
          cellUnit: "ms",
          cellDecimals: 1,
        },
        range
      )
    ).toMatchObject({
      mode: "scheme",
      scheme: "reds",
      steps: 4,
      exponential: true,
      exponent: 2,
      reverse: true,
      low: 1,
      high: 9,
      labelLow: 1,
      gap: 2,
      radius: 3,
      hideBelow: 1,
      hideAbove: 7,
      showValues: "always",
      legend: false,
      unit: "ms",
      decimals: 1,
    })
  })

  it("starts a scheme at the smallest cell", () => {
    expect(heatmapLook({ colorMode: "scheme" }, range).low).toBe(2)
    expect(heatmapLook({ showValues: "auto" }, range).showValues).toBe("auto")
  })
})

describe("cell paint and legend", () => {
  const look = heatmapLook({}, { min: 0, max: 10 })

  it.each<[string, Record<string, unknown>, number, number]>([
    ["scales opacity linearly", {}, 10, 1],
    ["starts at the minimum opacity", {}, 0, 0.1],
    ["curves an exponential scale", { colorScale: "exponential" }, 2.5, 0.55],
    ["snaps to steps", { colorSteps: 3 }, 4, 0.55],
    ["reverses", { colorReverse: true }, 10, 0.1],
  ])("%s", (_, display, value, alpha) => {
    expect(
      cellPaint(heatmapLook(display, { min: 0, max: 10 }), value).alpha
    ).toBeCloseTo(alpha)
  })

  it("draws a scheme at full opacity", () => {
    expect(
      cellPaint(heatmapLook({ colorMode: "scheme" }, { min: 0, max: 10 }), 5)
        .alpha
    ).toBe(1)
  })

  it.each<[string, Record<string, unknown>, number[]]>([
    ["has five steps", {}, [0, 2.5, 5, 7.5, 10]],
    ["has fewer steps when the color has fewer", { colorSteps: 3 }, [0, 5, 10]],
    ["shows the top of the range with one step", { colorSteps: 1 }, [10]],
  ])("a legend %s", (_, display, values) => {
    expect(
      legendScale(heatmapLook(display, { min: 0, max: 10 })).map(
        (step) => step.value
      )
    ).toEqual(values)
    expect(look.legend).toBe(true)
  })
})

describe("legend text", () => {
  it("describes the color scale with the given format", () => {
    expect(legendDescription(heatmapLook({}, { min: 1, max: 9 }), String)).toBe(
      "Color scale from 1 to 9"
    )
  })

  it("formats counts with the decimals they share", () => {
    const format = formatCounts([1, 2.5])
    expect([format(1), format(2.5)]).toEqual(["1.0", "2.5"])
    expect(formatCounts([1000], "ms", 0)(1000)).toBe("1 s")
  })
})

describe("visible cells", () => {
  it.each<[number | null, boolean]>([
    [null, false],
    [0, false],
    [1, true],
    [5, false],
  ])("treats %j as visible: %s", (value, visible) => {
    expect(visibleCell({ hideBelow: 0, hideAbove: 5 }, value)).toBe(visible)
  })
})

describe("cell geometry", () => {
  it("insets a cell by its gap and keeps at least one pixel", () => {
    expect(insetCell({ left: 0, top: 0, width: 10, height: 6 }, 2)).toEqual({
      left: 1,
      top: 1,
      width: 8,
      height: 4,
    })
    expect(insetCell({ left: 0, top: 0, width: 1, height: 1 }, 4)).toEqual({
      left: 0,
      top: 0,
      width: 1,
      height: 1,
    })
  })

  it.each<[Parameters<typeof labelFits>[0], number, number, number, boolean]>([
    ["never", 100, 20, 1, false],
    ["always", 1, 1, 100, true],
    ["auto", 40, 20, 10, true],
    ["auto", 10, 20, 10, false],
    ["auto", 40, 10, 10, false],
  ])(
    "decides whether a %s label fits a %d by %d box",
    (show, width, height, text, fits) => {
      expect(labelFits(show, { left: 0, top: 0, width, height }, text)).toBe(
        fits
      )
    }
  )

  it("places cells from the bottom row up", () => {
    const m = model()
    expect(cellBox(m, { row: 0, col: 0 }, 30, 20)).toEqual({
      left: 0,
      top: 10,
      width: 10,
      height: 10,
    })
    expect(cellCenter(m, { row: 1, col: 2 }, 30, 20)).toEqual({ x: 25, y: 5 })
  })
})

describe("columns under the pointer", () => {
  it.each<[number[], number, number | null]>([
    [[], 5, null],
    [[10], 10, 0],
    [[10], 11, null],
    [[0, 10, 20], 4, 0],
    [[0, 10, 20], 16, 2],
    [[0, 10, 20], -6, null],
    [[0, 10, 20], 26, null],
    [[0, 10, 20], 24, 2],
  ])("finds the column of %j at %d", (xs, x, col) => {
    expect(columnAt(xs, x)).toBe(col)
  })
})

describe("keyboard steps", () => {
  it("knows its keys", () => {
    expect(isHeatmapKey("Home")).toBe(true)
    expect(isHeatmapKey("Enter")).toBe(false)
  })

  it("has nowhere to go in an empty model", () => {
    expect(stepCell(model({ rows: [] }), null, "Home")).toBeNull()
    expect(stepCell(model({ xs: [] }), null, "Home")).toBeNull()
  })

  it.each<[Parameters<typeof stepCell>[2], { row: number; col: number }]>([
    ["Home", { row: 1, col: 0 }],
    ["End", { row: 1, col: 2 }],
  ])("enters the top row with %s", (key, cell) => {
    expect(stepCell(model(), null, key)).toEqual(cell)
  })

  it.each<[Parameters<typeof stepCell>[2], { row: number; col: number }]>([
    ["ArrowUp", { row: 1, col: 1 }],
    ["ArrowDown", { row: 0, col: 1 }],
    ["ArrowLeft", { row: 0, col: 0 }],
    ["ArrowRight", { row: 0, col: 2 }],
    ["Home", { row: 0, col: 0 }],
    ["End", { row: 0, col: 2 }],
  ])("moves with %s", (key, cell) => {
    expect(stepCell(model(), { row: 0, col: 1 }, key)).toEqual(cell)
  })

  it("stays inside the grid at its edges", () => {
    expect(stepCell(model(), { row: 1, col: 2 }, "ArrowRight")).toEqual({
      row: 1,
      col: 2,
    })
    expect(stepCell(model(), { row: 0, col: 0 }, "ArrowDown")).toEqual({
      row: 0,
      col: 0,
    })
  })
})

describe("cell text", () => {
  const format = (value: number) => `${value}!`

  it.each<
    [string, Partial<HeatmapModel>, { row: number; col: number }, RegExp]
  >([
    [
      "names the bucket and count",
      {},
      { row: 0, col: 0 },
      /to .*, bucket 0 - 1, count 1!$/,
    ],
    ["writes a dash for an empty cell", {}, { row: 0, col: 1 }, /count -$/],
    [
      "extends the last column by the step before it",
      {},
      { row: 1, col: 2 },
      / to .*, bucket 1 - 2, count 6!$/,
    ],
    [
      "names the series and value of an ordinal model",
      { mode: "ordinal" },
      { row: 1, col: 0 },
      /, series 1 - 2, value 4!$/,
    ],
  ])("%s", (_, extra, cell, text) => {
    expect(cellText(model(extra), cell, format, "UTC")).toMatch(text)
  })

  it("names only the start of a single column", () => {
    expect(
      cellText(
        model({ xs: [t0], cells: [[1], [2]] }),
        { row: 0, col: 0 },
        format,
        "UTC"
      )
    ).toBe("2026-11-21 10:00:00, bucket 0 - 1, count 1!")
  })
})
