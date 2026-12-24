import { describe, expect, it } from "vitest"

import { frame, num, str } from "@/test/panel-frames"

import { configProps, rowsToFields } from "./rows-to-fields"

describe("rows to fields", () => {
  it("reads numbers from numbers and text, and units from text", () => {
    expect(
      configProps([
        ["min", 1],
        ["max", " 9 "],
        ["unit", "ms"],
      ])
    ).toEqual({ min: 1, max: 9, unit: "ms" })
  })

  it.each<[unknown]>([[" "], ["x"], [null], [Infinity]])(
    "ignores a limit of %o",
    (value) => {
      expect(configProps([["min", value]])).toBeUndefined()
    }
  )

  it.each([[-1], [11], [1.5]])("ignores %d decimals", (value) => {
    expect(configProps([["decimals", value]])).toBeUndefined()
  })

  it("keeps whole decimals up to ten and ignores empty text", () => {
    expect(
      configProps([
        ["decimals", 10],
        ["unit", ""],
      ])
    ).toEqual({ decimals: 10 })
  })

  it("takes the first other field as the value when none is a number", () => {
    const [out] = rowsToFields(
      [frame([str("name", ["a", null]), str("state", ["up", "down"])])],
      { type: "rowsToFields" }
    )
    expect(out?.fields).toEqual([
      { name: "a", type: "string", values: ["up"] },
      { name: "", type: "string", values: ["down"] },
    ])
  })

  it("leaves a frame without a value column as it is", () => {
    const wire = frame([str("name", ["a"])])
    expect(rowsToFields([wire], { type: "rowsToFields" })[0]?.fields).toEqual(
      wire.fields
    )
  })

  it("takes the first number as the value after the name column", () => {
    const [out] = rowsToFields(
      [frame([num("n", [5]), str("name", ["cpu"]), num("v", [7])])],
      { type: "rowsToFields" }
    )
    expect(out?.fields).toEqual([{ name: "cpu", type: "number", values: [5] }])
  })
})
