import { describe, expect, it } from "vitest"

import type { WireFrame } from "@/dashboards/queries"
import { dataPanel, frame, num, str, t0, time } from "@/test/panel-frames"

import { createFieldResolver, type FieldConfig } from "../field-config"
import { must } from "../must"
import { prepareFrames } from "../transforms"
import { alignFrames } from "./align"
import { exemplarAt, exemplarPoints, type ExemplarPoint } from "./exemplars"
import {
  bandBase,
  chartSeries,
  configuredKeys,
  ghostsDrawn,
  legendCells,
  nearestSpan,
  peerCursorAt,
  plotStateFor,
  thresholdsFor,
  thresholdValueAt,
  tooltipAnchor,
  type ChartSeries,
} from "./plot-model"
import {
  autoPointSize,
  axesInUse,
  axisRange,
  fillPercent,
  fillStyle,
  firstStackMode,
  linePattern,
  seriesStyles,
  settingsOf,
  timeseriesDisplay,
  type AxisSettings,
} from "./series-config"
import { candidateRows, tooltipRows, type StackEntry } from "./tooltip-rows"

function configOf(props: Record<string, unknown> = {}): FieldConfig {
  const panel = dataPanel("timeseries", props)
  const [prepared] = prepareFrames(panel, [
    frame([time([t0]), num("value", [1])]),
  ])
  const ready = must(prepared)
  return createFieldResolver(panel).configFor(ready, must(ready.fields[1]))
}

const base = configOf()
const slots = new Map<string, number>()

function aligned(key: string, values: (number | null)[], label = key) {
  return { key, label, values }
}

describe("series config", () => {
  it("draws isolated points larger only at the default point size", () => {
    expect(autoPointSize(base.pointSize)).toBe(8)
    expect(autoPointSize(3)).toBe(3)
  })

  it.each<[Parameters<typeof linePattern>[0], number[] | undefined]>([
    [{ lineStyle: "solid", lineWidth: 1 }, undefined],
    [{ lineStyle: "dashed", lineWidth: 1 }, [6, 4]],
    [{ lineStyle: "dashed", lineDash: [9, 1], lineWidth: 1 }, [9, 1]],
    [{ lineStyle: "dotted", lineWidth: 1 }, [2, 3]],
    [{ lineStyle: "square", lineWidth: 3 }, [3, 3]],
    [{ lineStyle: "square", lineWidth: 0 }, [1, 1]],
  ])("draws %o with dash %o", (config, dash) => {
    expect(linePattern(config, { dashed: [6, 4], dotted: [2, 3] })).toEqual(
      dash
    )
  })

  it("mixes a fill toward transparent", () => {
    expect(fillStyle("red", 30)).toBe(
      "color-mix(in oklab, red 30%, transparent)"
    )
  })

  it("colors a series' line, fill and points apart when each is set", () => {
    const [style] = seriesStyles(
      [aligned("a", [1])],
      [{ ...base, lineColor: "critical", fillColor: "#00ff00" }],
      slots
    )
    expect(style).toMatchObject({
      lineColor: "var(--threshold-critical)",
      fillColor: "#00ff00",
      pointColor: "var(--series-1)",
    })
  })

  it.each([
    ["bars", 0, 100],
    ["bars", 40, 40],
    ["line", 30, 30],
    ["points", 30, 0],
  ] as const)("fills %s with fill %i at %i percent", (style, fill, percent) => {
    expect(fillPercent(style, fill)).toBe(percent)
  })

  it("keeps the slot color for the palette and a fixed color when one is set", () => {
    const [palette, fixed] = seriesStyles(
      [aligned("a", [1]), aligned("b", [2])],
      [base, { ...base, color: "#ff0000", pointShape: "square" }],
      new Map([["b", 3]])
    )
    expect(palette?.color).toBe("var(--series-1)")
    expect(fixed?.color).toBe("#ff0000")
    expect(fixed?.pointShape).toBe("square")
    expect(palette?.pointShape).toBe("circle")
  })

  it("shades visible series from full to a floor and leaves a single one whole", () => {
    const shades = { ...base, colorMode: "shades" as const, color: "#00ff00" }
    const styles = seriesStyles(
      [aligned("a", [1]), aligned("b", [2]), aligned("c", [3])],
      [shades, shades, { ...shades, hidden: true }],
      slots
    )
    expect(styles.slice(0, 2).map(({ color }) => color)).toEqual([
      "color-mix(in oklab, #00ff00 100%, var(--background))",
      "color-mix(in oklab, #00ff00 45%, var(--background))",
    ])
    const [single] = seriesStyles([aligned("a", [1])], [shades], slots)
    expect(single?.color).toBe("#00ff00")
  })

  it("colors by name the same way whatever the slot", () => {
    const byName = { ...base, colorMode: "paletteByName" as const }
    const first = seriesStyles([aligned("a", [1], "api")], [byName], slots)
    const again = seriesStyles(
      [aligned("z", [1], "api")],
      [byName],
      new Map([["z", 5]])
    )
    expect(first[0]?.color).toBe(again[0]?.color)
  })

  it("colors by threshold from the chosen reducer, falling back to the slot", () => {
    const thresholds = {
      ...base,
      colorMode: "thresholds" as const,
      thresholds: [{ color: "ok" }, { value: 5, color: "critical" }],
    }
    const styles = seriesStyles(
      [
        aligned("low", [1, 2]),
        aligned("high", [9, 1]),
        aligned("empty", [null]),
      ],
      [
        thresholds,
        { ...thresholds, colorBy: "max" as const },
        { ...thresholds, thresholds: [] },
      ],
      slots
    )
    expect(styles.map(({ color }) => color)).toEqual([
      "var(--threshold-ok)",
      "var(--threshold-critical)",
      "var(--series-1)",
    ])
  })

  it("keeps the slot color by threshold for a series with no value", () => {
    const thresholds = {
      ...base,
      colorMode: "thresholds" as const,
      thresholds: [{ color: "warning" }],
    }
    const [style] = seriesStyles([aligned("a", [null])], [thresholds], slots)
    expect(style?.color).toBe("var(--series-1)")
  })

  it("colors by scheme across the data range unless something is missing", () => {
    const scheme = {
      ...base,
      colorMode: "scheme" as const,
      colorScheme: "greenYellowRed" as const,
    }
    const styles = seriesStyles(
      [aligned("a", [0]), aligned("b", [10]), aligned("c", [null])],
      [scheme, scheme, scheme],
      slots
    )
    expect(styles.map(({ color }) => color)).toEqual([
      "var(--threshold-ok)",
      "var(--threshold-critical)",
      "var(--series-1)",
    ])
    const fixedRange = seriesStyles(
      [aligned("a", [5])],
      [{ ...scheme, min: 0, max: 5 }],
      slots
    )
    expect(fixedRange[0]?.color).toBe("var(--threshold-critical)")
    const noScheme = seriesStyles(
      [aligned("a", [5])],
      [{ ...base, colorMode: "scheme" as const }],
      slots
    )
    expect(noScheme[0]?.color).toBe("var(--series-1)")
    const noRange = seriesStyles(
      [aligned("a", [Number.NaN])],
      [{ ...scheme, colorBy: "last" as const }],
      slots
    )
    expect(noRange[0]?.color).toBe("var(--series-1)")
  })

  it("falls back to the slot color for a mode a time series does not draw", () => {
    const [style] = seriesStyles(
      [aligned("a", [1])],
      [{ ...base, colorMode: "background" as never }],
      slots
    )
    expect(style?.color).toBe("var(--series-1)")
  })

  it("draws a configured line pattern over the slot's own dash", () => {
    const [dashed, slotted] = seriesStyles(
      [aligned("a", [1]), aligned("b", [1])],
      [{ ...base, lineStyle: "square" as const, lineWidth: 2 }, base],
      new Map([["b", 8]])
    )
    expect(dashed).toMatchObject({ dash: [2, 2], line: "dotted" })
    expect(slotted?.line).toBe("dashed")
    expect(slotted?.dash).toBeDefined()
  })

  it("draws stacked series with linear interpolation", () => {
    const [style] = seriesStyles(
      [aligned("a", [1])],
      [
        {
          ...base,
          stack: "normal" as const,
          lineInterpolation: "smooth" as const,
        },
      ],
      slots
    )
    expect(style?.interpolation).toBe("linear")
  })

  it("lists each axis once, marks percent stacks, and adds the panel axis for ghosts", () => {
    const axes = axesInUse(
      [
        { axis: "right", stack: "none" },
        { axis: "right", stack: "percent" },
        { axis: "right", stack: "none" },
      ],
      [{ ...base, unit: "bytes", min: 0, max: 9 }],
      { unit: "ms" },
      2
    )
    expect(axes.right).toMatchObject({
      percent: true,
      unit: "percentunit",
      min: undefined,
      max: undefined,
    })
    expect(axes.left).toMatchObject({ unit: "ms", percent: false })
    expect(axesInUse([], [], {}, 0)).toEqual({})
    expect(
      axesInUse([{ axis: "left", stack: "none" }], [base], { unit: "ms" }, 1)
        .left?.unit
    ).toBeUndefined()
  })

  it("names the first stacking mode in use", () => {
    expect(firstStackMode([{ stack: "none" }, { stack: "percent" }])).toBe(
      "percent"
    )
    expect(firstStackMode([{ stack: "none" }])).toBe("none")
  })

  const axis = (extra: Partial<AxisSettings> = {}): AxisSettings => ({
    ...settingsOf({}),
    ...extra,
  })

  it.each<
    [string, Partial<AxisSettings>, number | null, number | null, unknown]
  >([
    ["no data", {}, null, 5, [null, null]],
    ["a positive range from zero", {}, 0, 100, [0, 105]],
    ["an all-zero range", {}, 0, 0, [0, 1]],
    ["a range crossing zero", {}, -10, 10, [-11, 11]],
    ["a tight range", { tight: true }, 10, 20, [9.5, 20.5]],
    ["a tight flat range", { tight: true }, 10, 10, [9.5, 10.5]],
    ["soft limits", { softMin: -50, softMax: 500 }, 0, 100, [-50, 500]],
    ["a centered range", { centeredZero: true }, -10, 4, [-10.7, 10.7]],
    ["hard limits", { min: 2, max: 8 }, 0, 100, [2, 8]],
    ["a hard max below the hard min", { min: 10, max: 5 }, 0, 1, [10, 11]],
    ["a positive percent", { percent: true }, 0, 50, [0, 1]],
    ["a negative percent", { percent: true }, -5, -1, [-1, 0]],
    ["a mixed percent", { percent: true }, -5, 5, [-1, 1]],
    ["a zero percent", { percent: true }, 0, 0, [0, 1]],
    ["a log range", { scale: "log" }, 3, 300, [1, 1000]],
    ["a base 2 log range", { scale: "log", logBase: 2 }, 3, 9, [2, 16]],
    ["log limits", { scale: "log", min: 5, max: 50 }, 3, 300, [5, 50]],
    [
      "log limits that are not positive",
      { scale: "log", min: -1, max: 0 },
      3,
      300,
      [1, 1000],
    ],
    [
      "a log min above the data",
      { scale: "log", min: 100 },
      1,
      10,
      [100, 1000],
    ],
    [
      "log soft limits",
      { scale: "log", softMin: 0.1, softMax: 1e5 },
      3,
      300,
      [0.1, 1e5],
    ],
  ])("ranges %s", (_, extra, min, max, range) => {
    expect(axisRange(axis(extra), min, max)).toEqual(range)
  })

  it("reads the display with defaults for every unset key", () => {
    expect(timeseriesDisplay({})).toMatchObject({
      legend: "bottom",
      legendValues: [],
      tooltip: "single",
      tooltipSort: "desc",
      xAxis: "shown",
      legendSortDesc: false,
    })
    expect(
      timeseriesDisplay({
        legend: "right",
        legendMode: "table",
        legendSortBy: "name",
        tooltip: "all",
        tooltipSort: "asc",
        tooltipMaxWidth: 300,
        xAxis: "hidden",
      })
    ).toMatchObject({
      legend: "right",
      legendMode: "table",
      legendSortBy: "name",
      tooltip: "all",
      tooltipSort: "asc",
      tooltipMaxWidth: 300,
      xAxis: "hidden",
    })
  })
})

describe("tooltip rows", () => {
  const entries = [
    { hideInTooltip: false, values: [1, null] },
    { hideInTooltip: true, values: [2, 2] },
    {
      hideInTooltip: false,
      values: [null, null],
      nonFinite: [Number.NaN, null],
    },
    { hideInTooltip: false, values: [3, 3] },
  ]

  it("lists shown series with a number at the cursor, including non-finite ones", () => {
    expect(candidateRows(entries, 0, (index) => index !== 3)).toEqual([
      { index: 0, value: 1 },
      { index: 2, value: Number.NaN },
    ])
    expect(candidateRows(entries, 1, () => true)).toEqual([
      { index: 3, value: 3 },
    ])
  })

  const options = {
    sort: "none" as const,
    hideZeros: false,
    cumulative: false,
    stack: [] as StackEntry[],
  }
  const rows = [
    { index: 0, value: 2 },
    { index: 1, value: Number.NaN },
    { index: 2, value: 0 },
    { index: 3, value: 2 },
    { index: 4, value: Number.NaN },
    { index: 5, value: 5 },
  ]

  it("sorts ascending with non-finite values first and descending with them last", () => {
    expect(
      tooltipRows(rows, { ...options, sort: "asc" }, 10).rows.map(
        ({ index }) => index
      )
    ).toEqual([1, 4, 2, 0, 3, 5])
    expect(
      tooltipRows(rows, { ...options, sort: "desc" }, 10).rows.map(
        ({ index }) => index
      )
    ).toEqual([5, 0, 3, 2, 1, 4])
  })

  it("hides zeros and limits the rows while counting them all", () => {
    expect(tooltipRows(rows, { ...options, hideZeros: true }, 2)).toEqual({
      rows: [
        { index: 0, value: 2 },
        { index: 1, value: Number.NaN },
      ],
      total: 5,
    })
  })

  it("shows stacked series as running totals when cumulative", () => {
    const stack: StackEntry[] = [
      { stacked: true, below: null, value: 1 },
      { stacked: true, below: 0, value: 2 },
      { stacked: false, below: null, value: 7 },
      { stacked: true, below: 9, value: 4 },
    ]
    expect(
      tooltipRows(
        [
          { index: 0, value: 1 },
          { index: 1, value: 2 },
          { index: 2, value: 7 },
          { index: 3, value: 4 },
          { index: 4, value: 6 },
        ],
        { ...options, cumulative: true, stack },
        10
      ).rows
    ).toEqual([
      { index: 0, value: 1 },
      { index: 1, value: 3 },
      { index: 2, value: 7 },
      { index: 3, value: Number.NaN },
      { index: 4, value: 6 },
    ])
  })
})

describe("exemplars", () => {
  const wire = (extra: Partial<WireFrame>, fields: WireFrame["fields"]) => ({
    ...frame(fields),
    ...extra,
  })

  const series = [
    { key: "A-api", ref: "A", labels: { job: "api" }, scale: "y2" },
    { key: "B", ref: "B", labels: undefined, scale: "y" },
  ]

  it("places exemplars inside the range on their series, trace id first", () => {
    const points = exemplarPoints(
      [
        wire({ ref: "A", labels: { job: "api" } }, [
          {
            name: "Time",
            type: "time",
            values: [1000, 2000, 3000, 4000, null],
          },
          { name: "Value", type: "number", values: [1, "x", Infinity, 4, 5] },
          str("pod", ["p1", "p2", "p3", "", "p5"]),
          str("trace_id", ["t1", "t2", "t3", "t4", "t5"]),
        ]),
        wire({ ref: "B" }, [
          { name: "Time", type: "time", values: [2000, 9000] },
          num("Value", [7, 8]),
        ]),
        wire({ ref: "C", labels: { job: "web" } }, [
          { name: "Time", type: "time", values: [2000] },
          num("Value", [9]),
          str("traceID", ["t9"]),
        ]),
        wire({ ref: "A" }, [num("Value", [1])]),
      ],
      series,
      [1, 5]
    )
    expect(points).toEqual([
      {
        x: 1,
        y: 1,
        seriesKey: "A-api",
        scale: "y2",
        labels: [
          ["trace_id", "t1"],
          ["pod", "p1"],
        ],
      },
      {
        x: 4,
        y: 4,
        seriesKey: "A-api",
        scale: "y2",
        labels: [["trace_id", "t4"]],
      },
      { x: 2, y: 7, seriesKey: "B", scale: "y", labels: [] },
      { x: 2, y: 9, scale: "y", labels: [["traceID", "t9"]] },
    ])
  })

  it("does not match a frame whose labels differ in count", () => {
    const [point] = exemplarPoints(
      [
        wire({ ref: "A", labels: { job: "api", pod: "p" } }, [
          { name: "Time", type: "time", values: [1000] },
          num("Value", [1]),
        ]),
      ],
      series,
      [0, 10]
    )
    expect(point?.seriesKey).toBeUndefined()
  })

  it("picks the nearest exemplar within the radius", () => {
    const at = (x: number): ExemplarPoint => ({
      x,
      y: 0,
      scale: "y",
      labels: [],
    })
    const points = [at(10), at(4), at(5), at(30)]
    const toPx = (point: ExemplarPoint): [number, number] => [point.x, 0]
    expect(exemplarAt(points, 5, 0, 3, toPx)).toBe(points[2])
    expect(exemplarAt(points, 20, 0, 3, toPx)).toBeNull()
  })
})

describe("aligning frames", () => {
  it("aligns series on every finite time and keeps non-finite values apart", () => {
    const panel = dataPanel("timeseries")
    const frames = prepareFrames(panel, [
      frame([
        { name: "Time", type: "time", values: [t0, t0 + 1000, "x", null] },
        { name: "a", type: "number", values: [1, Infinity, 3, Number.NaN] },
      ]),
      frame([
        { name: "Time", type: "time", values: [t0 + 2000, t0 + 1000] },
        num("b", [5, 6]),
      ]),
      frame([str("name", ["x"])]),
    ])
    const result = alignFrames(frames, (_, field) => field.name)
    expect(result.series.map(({ label, values }) => [label, values])).toEqual([
      ["a", [1, null, undefined]],
      ["b", [undefined, 6, 5]],
    ])
    expect(result.series[0]?.nonFinite).toEqual([
      undefined,
      Infinity,
      undefined,
    ])
    expect(result.series[1]?.nonFinite).toBeUndefined()
  })
})

describe("plot model", () => {
  const field = (values: unknown[]) => ({
    name: "v",
    type: "number" as const,
    values,
  })
  const entry = (key: string, values: (number | null)[], label = key) => ({
    key,
    label,
    values,
    field: field(values),
  })

  it("leaves hidden series out of the chart and its color slots", () => {
    const list = [entry("a", [1]), entry("b", [2]), entry("c", [3])]
    const configs = [base, { ...base, hidden: true }, base]
    expect(configuredKeys(list, configs)).toEqual(["a", "c"])
    const chart = chartSeries(
      [{ ...must(list[0]), nonFinite: [Infinity] }, ...list.slice(1)],
      configs,
      new Map()
    )
    expect(chart.map(({ key, color }) => [key, color])).toEqual([
      ["a", "var(--series-1)"],
      ["c", "var(--series-2)"],
    ])
    expect(chart[0]?.nonFinite).toEqual([Infinity])
    expect(chart[1]?.nonFinite).toBeUndefined()
  })

  function charted(
    configs: FieldConfig[],
    values: (number | null)[][],
    labels: string[]
  ): ChartSeries[] {
    return chartSeries(
      values.map((cells, index) =>
        entry(String(index), cells, must(labels[index]))
      ),
      configs,
      new Map()
    )
  }

  it("bands a series to the one it fills below to, unless stacked or missing", () => {
    const series = charted(
      [
        { ...base, fillBelowTo: "min" },
        base,
        { ...base, fillBelowTo: "nobody" },
        { ...base, fillBelowTo: "min", stack: "normal", fill: 30 },
      ],
      [[5], [1], [2], [3]],
      ["max", "min", "other", "stacked"]
    )
    const { state, stacked } = plotStateFor([1], [[0]], series, new Set())
    expect(state.bands).toEqual([
      {
        series: [2, 3],
        dir: -1,
        fill: { color: "var(--series-1)", percent: 20 },
      },
    ])
    expect(stacked).toEqual([false, false, false, true])
    expect(state.data).toHaveLength(6)
  })

  it("keeps a fill-below band's own fill when it has one", () => {
    const series = charted(
      [{ ...base, fillBelowTo: "min", fill: 35 }, base],
      [[5], [1]],
      ["max", "min"]
    )
    expect(
      plotStateFor([1], [], series, new Set()).state.bands[0]?.fill?.percent
    ).toBe(35)
  })

  it("bands stacked series to the one below, by direction, and unstacks hidden ones", () => {
    const stack = { ...base, stack: "normal" as const }
    const series = charted(
      [stack, stack, stack, stack, stack],
      [
        [1, 2],
        [3, 4],
        [-1, -2],
        [-3, -4],
        [5, 6],
      ],
      ["up", "upper", "down", "lower", "hidden"]
    )
    const { state, below, stacked } = plotStateFor(
      [1, 2],
      [],
      series,
      new Set(["4"])
    )
    expect(below).toEqual([null, 0, null, 2, null])
    expect(stacked).toEqual([true, true, true, true, false])
    expect(state.bands).toEqual([
      { series: [2, 1], dir: -1 },
      { series: [4, 3], dir: 1 },
    ])
    expect(state.data[5]).toEqual([5, 6])
  })

  it("draws ghosts unless the left axis stacks to percent", () => {
    const ghosts = [[1, 2]]
    expect(ghostsDrawn([{ axis: "left", stack: "normal" }], ghosts)).toEqual(
      ghosts
    )
    expect(ghostsDrawn([{ axis: "right", stack: "percent" }], ghosts)).toEqual(
      ghosts
    )
    expect(ghostsDrawn([{ axis: "left", stack: "percent" }], ghosts)).toEqual(
      []
    )
  })

  it("places a percentage threshold within the axis range", () => {
    expect(thresholdValueAt(25, "percentage", 100, 200)).toBe(125)
    expect(thresholdValueAt(25, "absolute", 100, 200)).toBe(25)
  })

  it("joins short gaps and transforms values before drawing", () => {
    const series = charted(
      [
        { ...base, spanNulls: 1500 },
        { ...base, valueTransform: "negativeY" },
      ],
      [
        [1, null, 3],
        [1, 2, 3],
      ],
      ["a", "b"]
    )
    const { state } = plotStateFor([0, 1, 2], [], series, new Set())
    expect(state.data[1]).toEqual([1, null, 3])
    expect(state.data[2]).toEqual([-1, -2, -3])
  })

  it("fills legend cells with formatted numbers and plain text reductions", () => {
    const series = [
      { fieldValues: [1, 2.5], config: { ...base, unit: "ms" } },
      { fieldValues: [], config: base },
      { fieldValues: ["a", "b"], config: base },
    ]
    expect(legendCells(series, ["max", "allIsNull", "allValues"])).toEqual([
      ["2.5 ms", "false", "1, 2.5"],
      ["-", "true", ""],
      ["-", "false", "a, b"],
    ])
  })

  it("draws threshold lines from the first left series or the panel", () => {
    const left: AxisSettings = { percent: false }
    const thresholds = [{ color: "ok" }, { value: 5, color: "critical" }]
    expect(thresholdsFor([], undefined, {})).toBeNull()
    expect(thresholdsFor([], { percent: true }, { thresholds })).toBeNull()
    expect(thresholdsFor([], left, {})).toBeNull()
    expect(thresholdsFor([], left, { thresholds })).toEqual({
      list: thresholds,
      mode: "absolute",
      style: "dashed",
    })
    expect(
      thresholdsFor([], left, {
        thresholds,
        thresholdMode: "percentage",
        thresholdsStyle: "line",
      })
    ).toEqual({ list: thresholds, mode: "percentage", style: "line" })
    expect(
      thresholdsFor(
        [
          { axis: "right", config: base },
          {
            axis: "left",
            config: { ...base, thresholds, thresholdsStyle: "area" },
          },
        ],
        left,
        {}
      )
    ).toEqual({ list: thresholds, mode: "absolute", style: "area" })
  })

  it.each([
    [7, false, null, 7],
    [7, true, null, 0],
    [7, true, { drawn: 3 }, 3],
    [7, true, { drawn: null }, 0],
  ])(
    "bases a band drawn at %i (stacked %s, lower %o) at %i",
    (drawn, stacked, lower, at) => {
      expect(bandBase(drawn, stacked, lower)).toBe(at)
    }
  )

  it("picks the span nearest the cursor, inside one first", () => {
    const spans = [
      [10, 20],
      [40, 30],
      [60, 70],
    ] as const
    expect(nearestSpan(spans, 35)).toBe(1)
    expect(nearestSpan(spans, 0)).toBe(0)
    expect(nearestSpan(spans, 55)).toBe(2)
    expect(nearestSpan(spans, 26)).toBe(1)
  })

  it.each([
    [
      { idx: 1, left: 10, top: 5 },
      true,
      false,
      { idx: 1, left: 10, top: 5, peer: false },
    ],
    [
      { idx: 1, left: 10 },
      false,
      true,
      { idx: 1, left: 10, top: 0, peer: true },
    ],
    [{ idx: 1, left: 10 }, false, false, null],
    [{ idx: null, left: 10 }, true, false, null],
    [{ idx: 1, left: -1 }, true, false, null],
    [{ idx: 1 }, true, false, null],
  ])("anchors the tooltip for cursor %o", (cursor, over, peer, anchor) => {
    expect(tooltipAnchor(cursor, over, peer)).toEqual(anchor)
  })

  it.each([
    [null, { left: -10, top: -10 }],
    [Number.NaN, { left: -10, top: -10 }],
    [-1, { left: -10, top: -10 }],
    [201, { left: -10, top: -10 }],
    [50, { left: 50, top: 40 }],
  ])("places a peer cursor at %s", (left, at) => {
    expect(peerCursorAt(left, 200, 80)).toEqual(at)
  })
})
