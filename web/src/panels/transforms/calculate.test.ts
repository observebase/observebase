import { describe, expect, it } from "vitest"

import type { WireFrame } from "@/dashboards/queries"
import type { Transform } from "@/spec"
import { dataPanel, frame, minute, num, t0, time } from "@/test/panel-frames"

import { prepareFrames } from "./index"

type Calculate = Omit<Extract<Transform, { type: "calculateField" }>, "type">

function calculate(wire: WireFrame[], options: Omit<Calculate, "alias">) {
  return prepareFrames(
    dataPanel("table", {
      transform: [{ type: "calculateField", alias: "x", ...options }],
    }),
    wire
  )
}

function calculated(wire: WireFrame[], options: Omit<Calculate, "alias">) {
  return calculate(wire, options)[0]?.fields.find(({ name }) => name === "x")
    ?.values
}

const plain = [frame([num("a", [10, 0, null]), num("b", [1, 2, 3])])]

describe("calculate field", () => {
  it.each<[string, Omit<Calculate, "alias">, unknown[] | undefined]>([
    ["leaves an overflowing power empty", { expr: "a ^ 400" }, [null, 0, null]],
    [
      "leaves an infinite logarithm empty",
      { unary: { fn: "ln", field: "a" } },
      [Math.log(10), null, null],
    ],
    [
      "reduces no row when no field is included",
      { reduceRow: "sum", include: ["nope"] },
      undefined,
    ],
    [
      "applies no unary function to a missing field",
      { unary: { field: "nope" } },
      undefined,
    ],
    [
      "keeps no running total of a missing field",
      { cumulative: { field: "nope" } },
      undefined,
    ],
    [
      "skips empty rows in a running total",
      { cumulative: { field: "a" } },
      [10, 10, null],
    ],
    [
      "takes no window over a missing field",
      { window: { field: "nope" } },
      undefined,
    ],
    [
      "takes a window a tenth of the rows wide by default",
      { window: { field: "b" } },
      [1, 2, 3],
    ],
    [
      "skips empty rows in a window",
      { window: { field: "a", size: 2 } },
      [10, 5, null],
    ],
  ])("%s", (_name, options, expected) => {
    expect(calculated(plain, options)).toEqual(expected)
  })

  it("places a single row at the start as a percentile", () => {
    expect(
      calculated([frame([num("a", [5])])], { index: { percentile: true } })
    ).toEqual([0])
  })

  it("takes a window over a field with no numbers", () => {
    expect(
      calculated([frame([num("a", [null, null])])], { window: { size: 2 } })
    ).toEqual([null, null])
  })

  it("replaces every field when there is no time", () => {
    expect(
      calculate(plain, { expr: "a + b", replace: true })[0]?.fields.map(
        ({ name }) => name
      )
    ).toEqual(["x"])
  })

  const at = [t0, t0 + minute]

  it("joins frames on a shared time before calculating", () => {
    const out = calculate(
      [
        frame([time(at), num("a", [1, 2])]),
        frame([time(at), num("b", [10, 20])]),
      ],
      { expr: "a + b" }
    )
    expect(out).toHaveLength(1)
    expect(out[0]?.fields.find(({ name }) => name === "x")?.values).toEqual([
      11, 22,
    ])
  })

  it("joins frames even when the expression names no field", () => {
    expect(
      calculate(
        [
          frame([time(at), num("a", [1, 2])]),
          frame([time(at), num("b", [3, 4])]),
        ],
        { expr: "nope + 1" }
      )
    ).toHaveLength(1)
  })

  it.each<[string, WireFrame[]]>([
    ["without a time", [frame([num("a", [1])]), frame([num("b", [2])])]],
    [
      "with differently named times",
      [
        frame([time(at), num("a", [1, 2])]),
        frame([{ name: "ts", type: "time", values: at }, num("b", [3, 4])]),
      ],
    ],
  ])("calculates frames %s apart", (_name, wire) => {
    expect(calculate(wire, { expr: "a + b" })).toHaveLength(2)
  })
})
