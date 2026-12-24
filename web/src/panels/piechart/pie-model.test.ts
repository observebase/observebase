import { describe, expect, it } from "vitest"

import { must } from "../must"
import {
  legendCells,
  orderSlices,
  pieModel,
  pieOptions,
  sliceLabelLines,
  slicePath,
  tooltipRows,
  type PieEntry,
} from "./pie-model"

function entry(
  key: string,
  value: number | null,
  patch: Partial<PieEntry> = {}
): PieEntry {
  return {
    key,
    name: key.toUpperCase(),
    value,
    text: value === null ? "-" : String(value),
    color: `c-${key}`,
    hideInLegend: false,
    hideInTooltip: false,
    ...patch,
  }
}

const entries = [
  entry("a", 30),
  entry("b", null),
  entry("c", 0),
  entry("d", 10),
  entry("e", null),
]

describe("pie model", () => {
  it.each<["asc" | "desc", string[]]>([
    ["asc", ["c", "d", "a", "b", "e"]],
    ["desc", ["a", "d", "c", "b", "e"]],
  ])("orders slices %s with empty values last", (order, keys) => {
    expect(orderSlices(entries, order).map(({ key }) => key)).toEqual(keys)
  })

  it("keeps the order as given", () => {
    expect(orderSlices(entries, "none")).toBe(entries)
  })

  it("shares the total among drawn slices and gives a hidden one its own share", () => {
    const model = pieModel(entries, new Set(["d"]))
    expect(model.total).toBe(30)
    expect(model.slices.map(({ key }) => key)).toEqual(["a"])
    expect([...model.percents]).toEqual([
      ["a", 100],
      ["b", null],
      ["c", 0],
      ["d", 25],
      ["e", null],
    ])
  })

  it("writes percents in legend cells and leaves unknown ones empty", () => {
    const { percents } = pieModel(entries)
    expect(
      legendCells(entries.slice(0, 2), percents, ["value", "percent"])
    ).toEqual([
      ["30", "75.0%"],
      ["-", ""],
    ])
    expect(legendCells([entry("x", 1)], percents, ["percent"])).toEqual([[""]])
  })

  it("lists the tooltip sorted with empty values last, without hidden or zero rows", () => {
    const { percents } = pieModel(entries)
    const options = {
      tooltip: "all",
      tooltipSort: "asc",
      tooltipHideZeros: true,
    } as const
    expect(
      tooltipRows(entries, percents, "a", options, new Set(["e"])).map(
        ({ key }) => key
      )
    ).toEqual(["d", "a", "b"])
    expect(
      tooltipRows(entries, percents, "a", {
        ...options,
        tooltipSort: "desc",
      }).map(({ key }) => key)
    ).toEqual(["a", "d", "b", "e"])
    expect(
      tooltipRows(entries, percents, "a", {
        ...options,
        tooltipSort: "none",
      }).map(({ key }) => key)
    ).toEqual(["a", "b", "d", "e"])
  })

  it("shows one tooltip row, or none for a hidden tooltip or row", () => {
    const { percents } = pieModel(entries)
    const options = {
      tooltip: "single",
      tooltipSort: "none",
      tooltipHideZeros: false,
    } as const
    expect(tooltipRows(entries, percents, "d", options)).toEqual([
      {
        key: "d",
        name: "D",
        text: "10",
        percent: "25.0%",
        color: "c-d",
        active: true,
      },
    ])
    expect(
      tooltipRows(entries, percents, "d", { ...options, tooltip: "hidden" })
    ).toEqual([])
    expect(tooltipRows(entries, percents, "nope", options)).toEqual([])
    expect(
      tooltipRows(
        [entry("a", 1, { hideInTooltip: true })],
        percents,
        "a",
        options
      )
    ).toEqual([])
  })

  it.each<[string[], string[]]>([
    [
      ["name", "value", "percent"],
      ["A", "30 (75.0%)"],
    ],
    [["value"], ["30"]],
    [["percent"], ["75.0%"]],
    [["name"], ["A"]],
  ])("labels a slice with %j", (labels, lines) => {
    const slice = must(pieModel(entries).slices[0])
    expect(
      sliceLabelLines(slice, pieOptions({ sliceLabels: labels }).sliceLabels, {
        title: 12,
        value: 14,
      }).map(({ text }) => text)
    ).toEqual(lines)
  })

  it("reads no slice labels from a value that is not a list", () => {
    expect(pieOptions({ sliceLabels: "name" }).sliceLabels).toEqual([])
  })

  it("draws a full turn as a circle, with a hole for a donut", () => {
    const full = slicePath(50, 50, 40, 0, 0, Math.PI * 2)
    expect(full.match(/M /g)).toHaveLength(1)
    expect(slicePath(50, 50, 40, 20, 0, Math.PI * 2).match(/M /g)).toHaveLength(
      2
    )
  })
})
