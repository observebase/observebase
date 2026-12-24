import { describe, expect, it } from "vitest"

import { sparklineHasArea, sparklinePoints } from "./sparkline-points"

describe("sparkline points", () => {
  it.each<[string, [number, number][], number, string[]]>([
    ["no points", [], 10, []],
    [
      "a rising line",
      [
        [0, 1],
        [10, 3],
      ],
      10,
      ["0.0,38.0", "600.0,2.0"],
    ],
    [
      "a flat line in the middle",
      [
        [0, 5],
        [10, 5],
      ],
      10,
      ["0.0,20.0", "600.0,20.0"],
    ],
    [
      "a flat zero line on the baseline",
      [
        [0, 0],
        [10, 0],
      ],
      10,
      ["0.0,38.0", "600.0,38.0"],
    ],
    ["one point", [[4, 2]], 10, ["0.0,20.0"]],
    [
      "the extremes of each column, in time order, when there are too many points",
      [0, 5, 1, 9, 2, 3, 8, 0, 4, 1].map((value, time) => [time, value]),
      2,
      ["0.0,38.0", "200.0,2.0", "400.0,6.0", "466.7,38.0", "600.0,34.0"],
    ],
    [
      "one point for a flat column",
      [
        [0, 1],
        [1, 1],
        [2, 1],
        [3, 1],
        [4, 2],
      ],
      1,
      ["0.0,38.0", "300.0,38.0", "600.0,2.0"],
    ],
  ])("draws %s", (_name, points, columns, drawn) => {
    expect(sparklinePoints(points, columns)).toEqual(drawn)
  })

  it.each([
    [false, undefined, true],
    [false, "line", false],
    [true, "area", false],
  ])(
    "fills the area under a sparkline when the tile is filled %s and the style is %s: %s",
    (filled, style, area) => {
      expect(sparklineHasArea(filled, style)).toBe(area)
    }
  )
})
