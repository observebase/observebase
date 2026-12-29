import { describe, expect, it } from "vitest"

import { axisTicks } from "@/lib/axis-ticks"
import type { WireFrame } from "@/dashboards/queries"
import type { DataPanel } from "@/spec"
import {
  dataPanel,
  frame,
  num,
  str,
  t0,
  time,
  times,
} from "@/test/panel-frames"

import { createFieldResolver } from "../field-config"
import { prepareFrames } from "../transforms"
import { linearScale } from "../value-axis"
import {
  barchartModel,
  barOptions,
  barRect,
  barSource,
  categoryBand,
  categoryLabelFit,
  chooseRotation,
  hitTest,
  labelSpot,
  legendEntries,
  lineHeightFor,
  rotatedExtent,
  rotatedOverhang,
  roundedBarPath,
  shareOf,
  showValuesOf,
  textWidthFor,
  thresholdMarks,
  tooltipIndexes,
  truncateLabel,
  type BarchartModel,
  type Layout,
} from "./barchart-model"

function sourceOf(
  wire: WireFrame[],
  display: Record<string, unknown> = {},
  extra: Partial<DataPanel> = {}
) {
  const panel = dataPanel("barchart", { display, ...extra })
  return barSource(
    panel,
    prepareFrames(panel, wire),
    createFieldResolver(panel),
    display,
    "UTC"
  )
}

function modelOf(
  wire: WireFrame[],
  display: Record<string, unknown> = {},
  extra: Partial<DataPanel> = {},
  size = { width: 400, height: 200 }
): BarchartModel {
  return barchartModel(sourceOf(wire, display, extra), display, size)
}

const instant = (name: string, value: number, extra: Partial<WireFrame> = {}) =>
  frame([time([t0]), num(name, [value])], extra)

describe("bar options", () => {
  it("reads the given options", () => {
    expect(
      barOptions({
        legend: "right",
        legendMode: "table",
        legendSortBy: "max",
        legendSortDesc: true,
        legendWidth: 120,
        tooltip: "all",
        tooltipSort: "desc",
        tooltipHideZeros: true,
        tooltipMaxWidth: 300,
        xTickRotation: -45,
        xTickSpacing: 100,
        xTickMaxLength: 8,
        barRadius: 0.2,
        fullHighlight: true,
        valueSize: 14,
      })
    ).toMatchObject({
      legend: "right",
      legendMode: "table",
      legendSortBy: "max",
      legendSortDesc: true,
      legendWidth: 120,
      tooltip: "all",
      tooltipSort: "desc",
      tooltipHideZeros: true,
      tooltipMaxWidth: 300,
      xTickRotation: -45,
      xTickSpacing: 100,
      xTickMaxLength: 8,
      barRadius: 0.2,
      fullHighlight: true,
      valueSize: 14,
    })
  })

  it.each<[Record<string, unknown>, Partial<ReturnType<typeof barOptions>>]>([
    [
      { legend: "hidden", tooltip: "hidden" },
      { legend: "hidden", tooltip: "hidden" },
    ],
    [
      { xTickRotation: "x", xTickSpacing: null, barRadius: Infinity },
      { xTickRotation: 0, xTickSpacing: 0, barRadius: 0 },
    ],
  ])("falls back for %j", (display, expected) => {
    expect(barOptions(display)).toMatchObject(expected)
  })

  it.each([
    ["always", "always"],
    ["never", "never"],
    ["sometimes", "auto"],
  ])("reads show values %s as %s", (value, mode) => {
    expect(showValuesOf({ showValues: value })).toBe(mode)
  })

  it.each<[unknown, number]>([
    [0.5, 0.5],
    [2, 1],
    [-1, 0],
    ["0.5", 0.7],
    [Number.NaN, 0.7],
  ])("clamps a share of %j to %d", (value, share) => {
    expect(shareOf({ barWidth: value }, "barWidth", 0.7)).toBe(share)
  })
})

describe("instant bar sources", () => {
  it("makes one category per frame named by its series", () => {
    const model = modelOf([
      instant("Value", 3, { labels: { job: "api" } }),
      instant("Value", 5, { labels: { job: "web" } }),
    ])
    expect(model.categories.map((c) => c.key)).toEqual(["#0", "#1"])
    expect(model.bars.map((row) => row.map((bar) => bar.value))).toEqual([
      [3],
      [5],
    ])
  })

  it("names categories by a text field and bars by their field", () => {
    const source = sourceOf([
      frame([str("host", ["a"]), num("cpu", [1]), num("mem", [2])]),
      frame([str("host", ["a"]), num("cpu", [3]), num("mem", [4])]),
      frame([str("host", ["b"]), num("cpu", [5]), num("mem", [Infinity])]),
    ])
    expect(source.categories.map((c) => c.label)).toEqual(["a", "b"])
    expect(source.columns.map((c) => c.series.name)).toEqual(["cpu", "mem"])
    expect([...(source.columns[1]?.byCategory.values() ?? [])]).toEqual([
      4,
      null,
    ])
  })

  it("names an unnamed category by its series label when it has no text", () => {
    const source = sourceOf([frame([num("cpu", [1]), num("mem", [2])])])
    expect(source.categories.map((c) => c.label)).toEqual(["cpu"])
    expect(source.columns.map((c) => c.series.name)).toEqual(["cpu", "mem"])
  })

  it("explains a chart with no number fields", () => {
    const source = sourceOf([frame([str("host", ["a"])])])
    expect(source.reason).toMatch(/needs a text or time field/)
    expect(modelOf([frame([str("host", ["a"])])])).toMatchObject({
      reason: source.reason,
      bars: [],
      max: 1,
      thresholds: null,
    })
  })

  it("colors bars by a color field or by the field color", () => {
    const panel = {
      overrides: [
        {
          match: { field: "level" },
          thresholds: [{ color: "red" }],
        },
        { match: { field: "mem" }, color: "blue" },
      ],
    }
    const wire = [
      frame([str("host", ["a"]), num("cpu", [1]), num("level", [1])]),
      frame([str("host", ["b"]), num("mem", [2])]),
    ]
    const source = sourceOf(wire, { colorByField: "level" }, panel)
    const cpu = source.columns.find((c) => c.series.name === "cpu")
    const mem = source.columns.find((c) => c.series.name === "mem")
    expect(cpu?.colors?.get(0)).toBe("red")
    expect(mem?.colors?.get(1)).toMatch(/blue|var\(/)
  })

  it("stops at five hundred categories and notes it", () => {
    const wire = Array.from({ length: 501 }, (_, i) =>
      frame([str("host", [`h${i}`]), num("v", [i])])
    )
    const source = sourceOf(wire)
    expect(source.categories).toHaveLength(500)
    expect(source.note).toBe("Showing the first 500 categories.")
  })
})

describe("bar sources over rows", () => {
  it("uses times as categories when no frame has text", () => {
    const source = sourceOf([
      frame([time(times(2)), num("cpu", [1, 2])]),
      frame([
        { name: "Time", type: "time", values: [t0, null] },
        num("mem", [3, 4]),
      ]),
    ])
    expect(source.categories.map((c) => c.title)).toEqual([
      "2026-11-21 10:00:00",
      "2026-11-21 10:01:00",
    ])
    expect(source.columns.map((c) => [...c.byCategory.values()])).toEqual([
      [1, 2],
      [3],
    ])
  })

  it("reads categories from the named x field and skips hidden fields", () => {
    const source = sourceOf(
      [
        frame([
          str("host", ["a", "b"]),
          num("rank", [1, 2]),
          num("cpu", [5, 6]),
          num("secret", [7, 8]),
        ]),
        frame([num("other", [1])]),
      ],
      { xField: "rank" },
      { overrides: [{ match: { field: "secret" }, hidden: true }] }
    )
    expect(source.categories.map((c) => c.key)).toEqual(["1", "2"])
    expect(source.columns.map((c) => c.series.name)).toEqual(["cpu"])
  })

  it("labels time categories that have no time as one moment", () => {
    const source = sourceOf(
      [
        frame([
          { name: "Time", type: "time", values: [null, null] },
          num("cpu", [1, 2]),
        ]),
      ],
      {
        xField: "Time",
      }
    )
    expect(source.categories).toEqual([])
  })

  it("explains a chart where no frame has the x field", () => {
    expect(
      sourceOf([frame([num("cpu", [1, 2])])], { xField: "host" })
    ).toMatchObject({
      categories: [],
      columns: [],
      reason: expect.any(String) as string,
    })
  })

  it("stops at five hundred categories and notes it", () => {
    const hosts = Array.from({ length: 502 }, (_, i) => `h${i}`)
    const source = sourceOf([
      frame([
        str("host", hosts),
        num(
          "v",
          hosts.map((_, i) => i)
        ),
      ]),
    ])
    expect(source.categories).toHaveLength(500)
    expect(
      modelOf([
        frame([
          str("host", hosts),
          num(
            "v",
            hosts.map(() => 1)
          ),
        ]),
      ]).note
    ).toBe("Showing the first 500 categories.")
  })

  it("lists legend entries with their values", () => {
    const source = sourceOf([
      frame([str("host", ["a", "b"]), num("cpu", [1, 2])]),
    ])
    expect(legendEntries(source)).toEqual([
      expect.objectContaining({
        label: "cpu",
        values: [1, 2],
        hideInLegend: false,
      }),
    ])
  })
})

describe("bar chart model", () => {
  const rows = (values: Record<string, (number | null)[]>) =>
    frame([
      str("host", ["a", "b"]),
      ...Object.entries(values).map(([name, v]) => num(name, v)),
    ])

  it.each<[Record<string, unknown>, { width: number; height: number }, string]>(
    [
      [
        { orientation: "horizontal" },
        { width: 400, height: 200 },
        "horizontal",
      ],
      [{ orientation: "vertical" }, { width: 200, height: 400 }, "vertical"],
      [{}, { width: 200, height: 400 }, "horizontal"],
      [{}, { width: 400, height: 200 }, "vertical"],
    ]
  )("orients %j in a %j box as %s", (display, size, orientation) => {
    expect(
      modelOf([rows({ cpu: [1, 2] })], display, {}, size).orientation
    ).toBe(orientation)
  })

  it("stacks positive and negative values apart and rounds the outer ends", () => {
    const model = modelOf(
      [rows({ a: [1, -1], b: [2, -2], c: [null, 3] })],
      {},
      { stack: "normal" }
    )
    expect(
      model.bars[1]?.map((bar) => [bar.start, bar.end, bar.roundEnd])
    ).toEqual([
      [0, -1, false],
      [-1, -3, true],
      [0, 3, true],
    ])
    expect(model.slotCount).toBe(1)
    expect([model.min, model.max]).toEqual([-3, 3])
  })

  it("stacks to percent of each category", () => {
    const model = modelOf(
      [rows({ a: [1, 0], b: [3, 0] })],
      {},
      { stack: "percent" }
    )
    expect(model.bars[0]?.map((bar) => bar.end)).toEqual([25, 100])
    expect(model.bars[1]?.map((bar) => bar.end)).toEqual([0, 0])
    expect(model.axis).toMatchObject({ unit: "percent", decimals: 0 })
  })

  it("widens the range to the configured min and max", () => {
    const model = modelOf([rows({ a: [1, 2] })], {}, { min: -5, max: 10 })
    expect([model.min, model.max]).toEqual([-5, 10])
  })

  it("keeps a range of one when every value is zero", () => {
    const model = modelOf([rows({ a: [0, 0] })])
    expect([model.min, model.max]).toEqual([0, 1])
  })

  it("leaves hidden series out", () => {
    const source = sourceOf([rows({ a: [1, 2], b: [3, 4] })])
    const key = source.columns[0]?.series.key ?? ""
    const model = barchartModel(
      source,
      {},
      { width: 1, height: 1 },
      new Set([key])
    )
    expect(model.series.map((s) => s.name)).toEqual(["b"])
  })

  it("colors the axis by its series when asked", () => {
    const model = modelOf(
      [rows({ a: [1, 2] })],
      {},
      { axisColor: "series", color: "red" }
    )
    expect(model.axis.color).toBe(model.series[0]?.color)
  })

  it("reads fill, line width and color of a series", () => {
    const model = modelOf(
      [rows({ a: [1, 2] })],
      {},
      { fill: 50, lineWidth: 2, color: "green" }
    )
    expect(model.series[0]).toMatchObject({ fillOpacity: 0.5, borderWidth: 2 })
  })

  it.each<[string, Partial<DataPanel>, boolean]>([
    [
      "draws thresholds whose style is set",
      {
        thresholds: [{ color: "green" }, { value: 1, color: "red" }],
        thresholdsStyle: "line",
      },
      true,
    ],
    [
      "draws no thresholds whose style is not set",
      { thresholds: [{ color: "green" }, { value: 1, color: "red" }] },
      false,
    ],
    [
      "draws no thresholds whose style is off",
      {
        thresholds: [{ color: "green" }, { value: 1, color: "red" }],
        thresholdsStyle: "off",
      },
      false,
    ],
    [
      "draws no thresholds on a percent stack",
      {
        thresholds: [{ color: "green" }, { value: 1, color: "red" }],
        thresholdsStyle: "line",
        stack: "percent",
      },
      false,
    ],
  ])("%s", (_, extra, drawn) => {
    expect(modelOf([rows({ a: [1, 2] })], {}, extra).thresholds !== null).toBe(
      drawn
    )
  })
})

describe("threshold marks", () => {
  const list = [
    { color: "green" },
    { value: 5, color: "red" },
    { value: 50, color: "blue" },
  ]

  it("draws lines inside the range and dashes them", () => {
    expect(
      thresholdMarks({ list, mode: "absolute", style: "dashed" }, 0, 10)
    ).toEqual({
      dashed: true,
      lines: [{ at: 5, color: "red" }],
      bands: [],
    })
  })

  it("draws bands clipped to the range", () => {
    const marks = thresholdMarks(
      { list, mode: "absolute", style: "area" },
      0,
      10
    )
    expect(marks.lines).toEqual([])
    expect(marks.bands.map((band) => [band.from, band.to])).toEqual([
      [0, 5],
      [5, 10],
    ])
  })
})

describe("tooltip rows", () => {
  const model = {
    series: [
      { hideInTooltip: false },
      { hideInTooltip: true },
      { hideInTooltip: false },
    ],
    bars: [[{ value: 1 }, { value: 2 }, { value: null }]],
  } as unknown as Pick<BarchartModel, "series" | "bars">
  const options = {
    tooltip: "single" as const,
    tooltipSort: "none" as const,
    tooltipHideZeros: false,
  }

  it.each<[string, { category: number; bar: number | null }, object, number[]]>(
    [
      ["lists the hovered bar", { category: 0, bar: 0 }, {}, [0]],
      ["lists nothing off a bar", { category: 0, bar: null }, {}, []],
      [
        "lists nothing for a bar hidden from tooltips",
        { category: 0, bar: 1 },
        {},
        [],
      ],
      ["lists nothing for an empty bar", { category: 0, bar: 2 }, {}, []],
      [
        "lists every shown bar of the category",
        { category: 0, bar: null },
        { tooltip: "all" },
        [0],
      ],
      [
        "lists nothing outside the categories",
        { category: 3, bar: null },
        { tooltip: "all" },
        [],
      ],
    ]
  )("%s", (_, hit, extra, indexes) => {
    expect(tooltipIndexes(model, hit, { ...options, ...extra })).toEqual(
      indexes
    )
  })
})

describe("category labels", () => {
  it.each<
    [
      number,
      number,
      number,
      { xTickRotation: number; xTickSpacing: number },
      number,
    ]
  >([
    [3, 300, 20, { xTickRotation: 0, xTickSpacing: 0 }, 0],
    [30, 300, 60, { xTickRotation: 0, xTickSpacing: 0 }, 45],
    [30, 300, 60, { xTickRotation: -30, xTickSpacing: 0 }, -30],
    [30, 300, 60, { xTickRotation: 0, xTickSpacing: 50 }, 0],
  ])(
    "rotates %d labels over %d px",
    (count, across, widest, options, rotation) => {
      expect(chooseRotation(count, across, widest, options)).toBe(rotation)
    }
  )

  it.each<
    [
      boolean,
      number,
      number,
      number,
      { xTickRotation: number; xTickSpacing: number },
      { step: number; lineHeight: number },
    ]
  >([
    [
      true,
      30,
      300,
      45,
      { xTickRotation: 0, xTickSpacing: 0 },
      { step: 3, lineHeight: 16 },
    ],
    [
      true,
      3,
      300,
      0,
      { xTickRotation: 0, xTickSpacing: 0 },
      { step: 1, lineHeight: 16 },
    ],
    [
      false,
      30,
      300,
      0,
      { xTickRotation: 0, xTickSpacing: 0 },
      { step: 2, lineHeight: 13 },
    ],
    [
      false,
      30,
      300,
      0,
      { xTickRotation: 0, xTickSpacing: 40 },
      { step: 4, lineHeight: 16 },
    ],
    [
      false,
      0,
      0,
      0,
      { xTickRotation: 0, xTickSpacing: 0 },
      { step: 1, lineHeight: 16 },
    ],
  ])(
    "fits labels of a vertical chart %s",
    (vertical, count, across, rotation, options, fit) => {
      expect(
        categoryLabelFit(vertical, count, across, 40, rotation, options)
      ).toEqual(fit)
    }
  )
})

describe("bar geometry", () => {
  const layout = (orientation: Layout["orientation"]): Layout => ({
    orientation,
    plot: { width: 200, height: 100 },
    min: -10,
    max: 10,
    scale: linearScale,
    count: 2,
    slotCount: 2,
    groupWidth: 1,
    barWidth: 1,
  })

  it.each<[Layout["orientation"], object, object]>([
    [
      "vertical",
      { x: 150, y: 25, width: 50, height: 25 },
      { x: 100, y: 0, width: 100, height: 100 },
    ],
    [
      "horizontal",
      { x: 100, y: 75, width: 50, height: 25 },
      { x: 0, y: 50, width: 200, height: 50 },
    ],
  ])("places a %s bar and its category band", (orientation, rect, band) => {
    const l = layout(orientation)
    expect(barRect(l, 1, 1, { start: 0, end: 5 })).toEqual(rect)
    expect(categoryBand(l, 1)).toEqual(band)
  })

  it.each<[Layout["orientation"], boolean, RegExp]>([
    ["vertical", false, /^M0 20L0 2/],
    ["vertical", true, /^M0 0L10 0L10 18/],
    ["horizontal", false, /^M0 0L18 0/],
    ["horizontal", true, /^M20 0L2 0/],
  ])(
    "rounds the end of a %s bar, negative %s",
    (orientation, negative, path) => {
      expect(
        roundedBarPath(
          {
            x: 0,
            y: 0,
            width: orientation === "vertical" ? 10 : 20,
            height: orientation === "vertical" ? 20 : 10,
          },
          orientation,
          negative,
          0.2
        )
      ).toMatch(path)
    }
  )

  it("draws a square bar without a radius", () => {
    expect(
      roundedBarPath(
        { x: 0, y: 0, width: 10, height: 10 },
        "vertical",
        false,
        0
      )
    ).toBeNull()
  })

  it("finds the bar under the pointer", () => {
    const l = layout("vertical")
    const model = barchartModel(
      sourceOf([
        frame([str("h", ["a", "b"]), num("v", [5, null]), num("w", [5, 5])]),
      ]),
      {},
      { width: 1, height: 1 }
    )
    l.min = 0
    expect(hitTest(l, model, 25, 90)).toEqual({ category: 0, bar: 0 })
    expect(hitTest(l, model, 25, 10)).toEqual({ category: 0, bar: null })
    expect(hitTest(l, { ...model, bars: [] }, 25, 90)).toEqual({
      category: 0,
      bar: null,
    })
    expect(
      hitTest({ ...l, orientation: "horizontal" }, model, 500, 90)
    ).toEqual({ category: 1, bar: null })
  })
})

describe("value labels", () => {
  const plot = { width: 200, height: 100 }

  it.each<[string, Parameters<typeof labelSpot>, ReturnType<typeof labelSpot>]>(
    [
      [
        "hides labels set to never",
        [
          "never",
          { x: 0, y: 0, width: 50, height: 50 },
          "vertical",
          plot,
          10,
          { stacked: false, negative: false },
        ],
        null,
      ],
      [
        "hides labels on a thin bar",
        [
          "auto",
          { x: 0, y: 0, width: 10, height: 50 },
          "vertical",
          plot,
          10,
          { stacked: false, negative: false },
        ],
        null,
      ],
      [
        "puts a label inside a long bar",
        [
          "auto",
          { x: 0, y: 0, width: 30, height: 50 },
          "vertical",
          plot,
          10,
          { stacked: false, negative: false },
        ],
        "inside",
      ],
      [
        "puts a label above a short bar",
        [
          "auto",
          { x: 0, y: 50, width: 30, height: 5 },
          "vertical",
          plot,
          10,
          { stacked: false, negative: false },
        ],
        "outside",
      ],
      [
        "puts a label below a short negative bar",
        [
          "auto",
          { x: 0, y: 0, width: 30, height: 5 },
          "vertical",
          plot,
          10,
          { stacked: false, negative: true },
        ],
        "outside",
      ],
      [
        "puts a label right of a short horizontal bar",
        [
          "auto",
          { x: 0, y: 0, width: 5, height: 30 },
          "horizontal",
          plot,
          10,
          { stacked: false, negative: false, lineHeight: 20 },
        ],
        "outside",
      ],
      [
        "puts a label left of a short negative horizontal bar",
        [
          "auto",
          { x: 100, y: 0, width: 5, height: 30 },
          "horizontal",
          plot,
          10,
          { stacked: false, negative: true },
        ],
        "outside",
      ],
      [
        "hides a label that fits nowhere in a stack",
        [
          "auto",
          { x: 0, y: 50, width: 30, height: 5 },
          "vertical",
          plot,
          10,
          { stacked: true, negative: false },
        ],
        null,
      ],
      [
        "forces a label inside when always shown",
        [
          "always",
          { x: 0, y: 50, width: 30, height: 5 },
          "vertical",
          plot,
          10,
          { stacked: true, negative: false },
        ],
        "inside",
      ],
    ]
  )("%s", (_, args, spot) => {
    expect(labelSpot(...args)).toBe(spot)
  })
})

describe("axis and label measures", () => {
  it.each<
    [number, number, number, { min: number; max: number; ticks: number[] }]
  >([
    [0, 10, 5, { min: 0, max: 10, ticks: [0, 2, 4, 6, 8, 10] }],
    [-3, 7, 2, { min: -5, max: 10, ticks: [-5, 0, 5, 10] }],
    [0, 0.3, 0, { min: 0, max: 0.5, ticks: [0, 0.5] }],
  ])("ticks %d to %d in about %d steps", (min, max, count, ticks) => {
    expect(axisTicks(min, max, count)).toEqual(ticks)
  })

  it("measures rotated labels", () => {
    expect(rotatedOverhang(100, 0, 40)).toBe(0)
    expect(rotatedOverhang(100, -45, 40)).toBe(63)
    expect(rotatedOverhang(1, 45, 400)).toBe(0)
    expect(rotatedExtent(100, 90, 16)).toBe(100)
    expect(rotatedExtent(100, 0, 16)).toBe(16)
  })

  it.each<[string, number | undefined, string]>([
    ["checkout", undefined, "checkout"],
    ["checkout", 4, "chec…"],
    ["api", 4, "api"],
    ["🚀🚀🚀", 2, "🚀🚀…"],
  ])("truncates %s to %s characters", (label, length, text) => {
    expect(truncateLabel(label, length)).toBe(text)
  })

  it("sizes value text by its font size", () => {
    expect(lineHeightFor(10)).toBe(16)
    expect(lineHeightFor(20)).toBe(27)
    expect(textWidthFor("12", 12)).toBe(14)
  })
})
