import { describe, expect, it } from "vitest"

import { dataPanel, frame, num } from "@/test/panel-frames"

import { createFieldResolver } from "../field-config"
import { prepareFrames } from "../transforms"
import { lastNumber, numberSeries, usesFixedColor } from "./cells/cell-model"
import { sparkShape, type SparkOptions } from "./cells/sparkline-shape"
import {
  alignOf,
  columnWidths,
  initialSort,
  nestedGridHeight,
  pageSizeFor,
  tooltipSideOf,
} from "./table-layout"
import { tableModel } from "./table-model"

describe("table layout", () => {
  it.each<[number, boolean, number | null]>([
    [10, true, null],
    [11, true, 275],
    [11, false, 250],
  ])(
    "sizes a nested grid of %d rows with headers %s",
    (rows, headers, height) => {
      expect(nestedGridHeight(rows, headers)).toBe(height)
    }
  )

  it.each<
    [Parameters<typeof alignOf>[0], Parameters<typeof alignOf>[1], string]
  >([
    ["center", "number", "center"],
    ["auto", "number", "right"],
    ["auto", "string", "left"],
  ])("aligns %s %s cells %s", (align, type, side) => {
    expect(alignOf(align, type)).toBe(side)
  })

  it("opens auto tooltips on top", () => {
    expect(tooltipSideOf("auto")).toBe("top")
    expect(tooltipSideOf("left")).toBe("left")
  })

  it.each<
    [
      Parameters<typeof columnWidths>[0],
      number,
      boolean,
      ReturnType<typeof columnWidths>,
    ]
  >([
    [[{}, {}], 300, false, null],
    [[], 300, true, null],
    [
      [{ width: 50, minWidth: 80 }, {}],
      300,
      false,
      { widths: [80, 220], total: 300 },
    ],
    [
      [{ width: 50 }, { minWidth: 100 }],
      100,
      false,
      { widths: [50, 100], total: 150 },
    ],
    [[{ width: 50 }], 300, false, { widths: [50], total: 50 }],
    [[{}, {}], 300, true, { widths: [150, 150], total: 300 }],
  ])("sizes columns %j in %d px", (sizes, available, force, widths) => {
    expect(columnWidths(sizes, available, force)).toEqual(widths)
  })

  it("fits rows below a header and footer", () => {
    expect(pageSizeFor(200, "sm", { header: true, footerRows: 1 })).toBe(4)
    expect(pageSizeFor(200, "sm", { header: false, footerRows: 0 })).toBe(6)
    expect(pageSizeFor(10, "lg", { header: false, footerRows: 0 })).toBe(1)
  })

  it("sorts first by a column named by its label or field name", () => {
    const panel = dataPanel("table", {
      overrides: [{ match: { field: "v" }, displayName: "Value" }],
    })
    const { columns } = tableModel(
      prepareFrames(panel, [frame([num("v", [1]), num("w", [2])])]),
      createFieldResolver(panel),
      undefined
    )
    expect(initialSort(columns, { sortBy: "Value", sortDesc: true })).toEqual({
      key: "field:v",
      direction: "descending",
    })
    expect(initialSort(columns, { sortBy: "v" })).toEqual({
      key: "field:v",
      direction: "ascending",
    })
    expect(initialSort(columns, { sortBy: "x" })).toBeNull()
    expect(initialSort(columns, {})).toBeNull()
  })
})

describe("cell values", () => {
  it("tints only some cell types with a fixed color", () => {
    expect(usesFixedColor("background")).toBe(true)
    expect(usesFixedColor("json")).toBe(false)
  })

  it("reads number series and their last number", () => {
    expect(numberSeries("1,2")).toBeNull()
    expect(numberSeries([null, "x"])).toBeNull()
    expect(numberSeries([1, Infinity, 3])).toEqual([1, null, 3])
    expect(lastNumber([1, null])).toBe(1)
    expect(lastNumber([null])).toBeNull()
  })
})

describe("sparkline shapes", () => {
  const options: SparkOptions = {
    style: "line",
    interpolation: "linear",
    lineWidth: 1,
    fill: 0,
    points: "auto",
    pointSize: 2,
    spanNulls: false,
  }

  it("draws nothing without values", () => {
    expect(sparkShape([], options)).toEqual({
      paths: [],
      areas: [],
      dots: [],
      bars: [],
    })
  })

  it("marks a single value as a dot in the middle", () => {
    const shape = sparkShape([5], options)
    expect(shape.paths).toEqual([])
    expect(shape.dots).toEqual([[48, expect.any(Number) as number]])
  })

  it("breaks lines at gaps and fills under them", () => {
    const shape = sparkShape([1, 2, null, 3, 4, null], { ...options, fill: 20 })
    expect(shape.paths).toHaveLength(2)
    expect(shape.areas).toHaveLength(2)
    expect(shape.areas[0]).toMatch(/ Z$/)
  })

  it("joins across gaps and marks every point when asked", () => {
    const shape = sparkShape([1, null, 3], {
      ...options,
      spanNulls: true,
      points: "always",
    })
    expect(shape.paths).toHaveLength(1)
    expect(shape.dots).toHaveLength(2)
  })

  it.each<[SparkOptions["interpolation"], RegExp]>([
    ["stepBefore", /^M[\d.]+,[\d.]+ L[\d.]+,[\d.]+ L/],
    ["stepAfter", /^M[\d.]+,[\d.]+ L[\d.]+,[\d.]+ L/],
    ["smooth", / C/],
  ])("draws %s lines", (interpolation, path) => {
    expect(sparkShape([1, 3], { ...options, interpolation }).paths[0]).toMatch(
      path
    )
  })

  it("draws points without lines", () => {
    const shape = sparkShape([1, 2], {
      ...options,
      style: "points",
      points: "never",
    })
    expect(shape.paths).toEqual([])
    expect(shape.dots).toHaveLength(2)
  })
})
