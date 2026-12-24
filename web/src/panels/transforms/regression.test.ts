import { describe, expect, it } from "vitest"

import type { WireFrame } from "@/dashboards/queries"
import type { Transform } from "@/spec"
import { dataPanel, frame, minute, num, t0 } from "@/test/panel-frames"

import { prepareFrames } from "./index"

type Regression = Extract<Transform, { type: "regression" }>

function fit(wire: WireFrame[], options: Omit<Regression, "type"> = {}) {
  return prepareFrames(
    dataPanel("table", { transform: [{ type: "regression", ...options }] }),
    wire
  )
}

const line = frame([num("x", [1, 2, 3, 4]), num("y", [2, 4, 6, 8])])

describe("regression", () => {
  it.each<[string, WireFrame, Omit<Regression, "type">]>([
    ["a named field that is missing", line, { x: "nope" }],
    ["a frame with one number field", frame([num("x", [1, 2])]), {}],
    [
      "fewer than two usable points",
      frame([num("x", [1, null, 3]), num("y", [5, 6, null])]),
      {},
    ],
    [
      "points that all share one x",
      frame([num("x", [2, 2, 2]), num("y", [1, 2, 3])]),
      {},
    ],
    ["a polynomial of degree zero", line, { model: "polynomial", degree: 0 }],
  ])("adds no fit for %s", (_name, wire, options) => {
    expect(fit([wire], options)).toHaveLength(1)
  })

  it("predicts at every x when no count is given", () => {
    const [, fitted] = fit([line])
    expect(fitted?.fields[0]?.values).toEqual([1, 2, 3, 4])
    fitted?.fields[1]?.values.forEach((value, i) =>
      expect(value).toBeCloseTo(2 * (i + 1))
    )
    expect(fitted?.fields[1]?.name).toBe("y regression")
  })

  it("predicts a single point at the lowest x", () => {
    const [, fitted] = fit([line], { predictions: 1 })
    expect(fitted?.fields[0]?.values).toEqual([1])
  })

  it("fits a default degree polynomial and rounds predicted times", () => {
    const [, fitted] = fit(
      [
        frame([
          {
            name: "Time",
            type: "time",
            values: [t0, t0 + minute, t0 + 2 * minute],
          },
          num("y", [1, 4, 9]),
        ]),
      ],
      { model: "polynomial", predictions: 4 }
    )
    expect(fitted?.fields[0]?.values).toEqual([
      t0,
      t0 + 40000,
      t0 + 80000,
      t0 + 120000,
    ])
    expect(fitted?.fields[1]?.values[3]).toBeCloseTo(9)
  })

  it("fits a cubic exactly through its own points", () => {
    const [, fitted] = fit(
      [frame([num("x", [0, 1, 2, 3, 4]), num("y", [0, 1, 8, 27, 64])])],
      { model: "polynomial", degree: 3 }
    )
    fitted?.fields[1]?.values.forEach((value, i) =>
      expect(value).toBeCloseTo(i ** 3)
    )
  })
})
