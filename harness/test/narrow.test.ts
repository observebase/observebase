import { describe, expect, it } from "bun:test"
import {
  aborted,
  at,
  got,
  isRecord,
  jsonString,
  last,
  oneOf,
} from "../src/narrow"

describe("narrowing helpers", () => {
  it.each([
    [{}, true],
    [{ a: 1 }, true],
    [[], false],
    [null, false],
    ["x", false],
  ])("isRecord(%p) is %p", (value, want) => {
    expect(isRecord(value)).toBe(want)
  })

  it("checks membership of a string union", () => {
    expect(oneOf(["a", "b"], "b")).toBe(true)
    expect(oneOf(["a", "b"], "c")).toBe(false)
    expect(oneOf(["a"], 1)).toBe(false)
  })

  it("reads an index or the last item, refusing a missing one", () => {
    expect(at([1, 2], 1)).toBe(2)
    expect(last("abc")).toBe("c")
    expect(() => at([1], 3)).toThrow("no value at index 3 of 1")
    expect(() => last([])).toThrow(RangeError)
  })

  it("reads a map key, refusing a missing one", () => {
    const map = new Map([["a", 1]])
    expect(got(map, "a")).toBe(1)
    expect(() => got(map, "b")).toThrow("no value for the map key")
  })

  it("reads a JSON string and refuses anything else", () => {
    expect(jsonString('"x\\n"')).toBe("x\n")
    expect(() => jsonString("1")).toThrow("expected a JSON string")
    expect(() => jsonString("{")).toThrow(SyntaxError)
  })

  it("reads whether a signal is aborted", () => {
    const controller = new AbortController()
    expect(aborted(controller.signal)).toBe(false)
    controller.abort()
    expect(aborted(controller.signal)).toBe(true)
  })
})
