import { describe, expect, it } from "vitest"

import { sequenceDiff } from "./sequence-diff"

function shown(before: string, after: string): string {
  const signs = { same: "", add: "+", del: "-" }
  return sequenceDiff(before.split(""), after.split(""))
    .map(({ kind, item }) => signs[kind] + item)
    .join("")
}

describe("sequenceDiff", () => {
  it.each([
    ["abc", "abc", "abc"],
    ["abc", "axc", "a-b+xc"],
    ["", "ab", "+a+b"],
    ["ab", "", "-a-b"],
    ["aaa", "aa", "aa-a"],
    ["abcd", "acbd", "a-bc+bd"],
  ])("turns %s into %s as %s", (before, after, want) => {
    expect(shown(before, after)).toBe(want)
  })

  it("does not compare two very long middles item by item", () => {
    const long = (sign: string) =>
      Array.from({ length: 500 }, (_, index) => `${sign}${index}`)
    const steps = sequenceDiff(["a", ...long("x")], ["a", ...long("y")])
    expect(steps[0]).toEqual({ kind: "same", item: "a" })
    expect(steps.slice(1, 501).every(({ kind }) => kind === "del")).toBe(true)
    expect(steps.slice(501).every(({ kind }) => kind === "add")).toBe(true)
  })
})
