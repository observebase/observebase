import { describe, expect, it } from "vitest"

import { frame, other } from "@/test/panel-frames"

import { convertFieldType } from "./convert-type"

function convert(
  values: unknown[],
  conversion: {
    to: "number" | "string" | "time" | "boolean"
    dateFormat?: string
    joinWith?: string
  }
) {
  const [out] = convertFieldType([frame([other("v", values)])], {
    type: "convertFieldType",
    conversions: [{ field: "v", ...conversion }],
  })
  return out?.fields[0]
}

describe("convert field type", () => {
  it("reads numbers, leaving blanks and words empty", () => {
    expect(convert(["4", " ", "x", null, 2], { to: "number" })?.values).toEqual(
      [4, null, null, null, 2]
    )
  })

  it("writes text from lists, objects and scalars", () => {
    expect(
      convert([["a", "b"], { k: 1 }, 3, null], { to: "string", joinWith: "|" })
        ?.values
    ).toEqual(["a|b", '{"k":1}', "3", null])
  })

  it("reads times from numbers and text, with or without a format", () => {
    expect(
      convert([1000, Infinity, "2026-01-01T00:00:00Z", "nope", true], {
        to: "time",
      })?.values
    ).toEqual([1000, null, Date.parse("2026-01-01T00:00:00Z"), null, null])
    expect(
      convert(["2026-01-02"], { to: "time", dateFormat: "YYYY-MM-DD" })
        ?.values[0]
    ).toEqual(expect.any(Number))
  })

  it("reads booleans from flags, numbers and words", () => {
    expect(
      convert([true, 0, 2, Number.NaN, " TRUE ", "false", "maybe", {}], {
        to: "boolean",
      })
    ).toEqual({
      name: "v",
      type: "bool",
      values: [true, false, true, null, true, false, null, null],
    })
  })
})
