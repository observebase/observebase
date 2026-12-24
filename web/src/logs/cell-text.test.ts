import { describe, expect, it } from "vitest"

import { cellText } from "./cell-text"

describe("cellText", () => {
  it.each([
    [null, ""],
    [undefined, ""],
    ["a", "a"],
    [1.5, "1.5"],
    [false, "false"],
    [2n, "2"],
    [{ a: 1 }, '{"a":1}'],
    [Symbol("a"), ""],
  ])("shows %o as %j", (value, text) => {
    expect(cellText(value)).toBe(text)
  })
})
