import { describe, expect, it } from "vitest"

import { frame, num } from "@/test/panel-frames"

import {
  carriedProps,
  compareNumbers,
  compareValues,
  frameLabels,
  frameName,
  labelKeys,
  lastPresent,
} from "./names"

describe("frame names", () => {
  it("copies a frame's name and labels only when it has them", () => {
    expect(frameName({ name: "cpu" })).toEqual({ name: "cpu" })
    expect(frameName({})).toEqual({})
    expect(frameLabels({ labels: { job: "api" } })).toEqual({
      labels: { job: "api" },
    })
    expect(frameLabels({})).toEqual({})
  })

  it("sorts a frame's label keys and has none without labels", () => {
    expect(labelKeys(frame([], { labels: { b: "1", a: "2" } }))).toEqual([
      "a",
      "b",
    ])
    expect(labelKeys(frame([num("x", [1])]))).toEqual([])
  })

  it("carries a shared series name and the first config", () => {
    const config = { unit: "ms" }
    expect(
      carriedProps([
        { name: "a", type: "number", values: [], seriesName: "s" },
        { name: "b", type: "number", values: [], seriesName: "s", config },
      ])
    ).toEqual({ seriesName: "s", config })
    expect(
      carriedProps([
        { name: "a", type: "number", values: [], seriesName: "s" },
        { name: "b", type: "number", values: [], seriesName: "t" },
      ])
    ).toEqual({})
  })
})

describe("value order", () => {
  it("finds the last present value", () => {
    expect(lastPresent([1, 2, null, undefined])).toBe(2)
    expect(lastPresent([null, undefined])).toBeNull()
  })

  it.each([
    [1, 2, -1],
    [2, 1, 1],
    [2, 2, 0],
    [Number.NaN, 1, 1],
    [1, Number.NaN, -1],
    [Number.NaN, Number.NaN, 0],
  ])("compares %d with %d", (a, b, order) => {
    expect(compareNumbers(a, b)).toBe(order)
  })

  it.each<[unknown, unknown, number]>([
    [true, false, 1],
    [false, true, -1],
    [true, "a", 1],
    ["a", "b", -1],
    [3, 10, -1],
  ])("compares %o with %o", (a, b, order) => {
    expect(Math.sign(compareValues(a, b))).toBe(order)
  })
})
