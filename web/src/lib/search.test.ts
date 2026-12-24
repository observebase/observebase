import { describe, expect, it } from "vitest"

import { firstString, firstText, parseSearch, stringifySearch } from "./search"

describe("parseSearch", () => {
  it("reads repeated keys as a list", () => {
    expect(parseSearch("?a=1&b=x&a=2&a=3")).toEqual({
      a: ["1", "2", "3"],
      b: "x",
    })
    expect(parseSearch("var-env=prod")).toEqual({ "var-env": "prod" })
    expect(parseSearch("")).toEqual({})
  })
})

describe("stringifySearch", () => {
  it("writes primitives and lists and skips empty values", () => {
    expect(
      stringifySearch({
        a: ["1", "2"],
        b: 3,
        c: true,
        d: undefined,
        e: null,
        f: "x y",
      })
    ).toBe("?a=1&a=2&b=3&c=true&f=x+y")
    expect(stringifySearch({})).toBe("")
  })

  it("refuses an object value in development", () => {
    expect(() => stringifySearch({ a: { b: 1 } })).toThrow(
      'Search param "a" is not a string, number or boolean'
    )
  })

  it("round-trips through parseSearch", () => {
    const search = { from: "now-1h", "var-host": ["a", "b"] }
    expect(parseSearch(stringifySearch(search))).toEqual(search)
  })
})

describe("firstString and firstText", () => {
  it.each([
    ["a", "a", "a"],
    [["b", "c"], "b", "b"],
    [3, undefined, "3"],
    [[4], undefined, "4"],
    [undefined, undefined, undefined],
    [{}, undefined, undefined],
  ])("reads %j as %j and %j", (value, string, text) => {
    expect(firstString(value)).toBe(string)
    expect(firstText(value)).toBe(text)
  })
})
