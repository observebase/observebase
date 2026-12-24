import { describe, expect, it } from "vitest"

import { liveRegionText } from "./live-region"
import { countText, lowerFirst, nameParts, upperFirst } from "./text"
import { withoutKeys } from "./without-keys"

describe("upperFirst", () => {
  it("raises only the first letter", () => {
    expect(upperFirst("its query is not a search")).toBe(
      "Its query is not a search"
    )
    expect(upperFirst("")).toBe("")
  })
})

describe("lowerFirst", () => {
  it.each([
    ["Query failed", "query failed"],
    ["", ""],
    ["a", "a"],
  ])("lowers the first letter of %j", (text, lowered) => {
    expect(lowerFirst(text)).toBe(lowered)
  })
})

describe("countText", () => {
  it.each([
    [0, undefined, "0"],
    [999, undefined, "999"],
    [12345678, undefined, "12,345,678"],
    [500, { more: true }, "500+"],
    [99, { cap: 99 }, "99"],
    [100, { cap: 99 }, "99+"],
  ])("writes %s with %j as %s", (value, options, text) => {
    expect(countText(value, options)).toBe(text)
  })
})

describe("nameParts", () => {
  it.each([
    ["http_requests_total", ["http_", "requests_", "total"]],
    ["service.name", ["service.", "name"]],
    ["requestCount2XX", ["request", "Count2", "XX"]],
    ["plain", ["plain"]],
  ])("splits %j where a line may break", (name, parts) => {
    expect(nameParts(name)).toEqual(parts)
  })
})

describe("liveRegionText", () => {
  it("alternates a trailing no-break space so a repeated message is spoken again", () => {
    expect(liveRegionText("Saved", 0)).toBe("Saved")
    expect(liveRegionText("Saved", 1)).toBe("Saved ")
    expect(liveRegionText("", 1)).toBe("")
  })
})

describe("withoutKeys", () => {
  it("copies a value without the named keys", () => {
    const value = { a: 1, b: 2, c: 3 }
    expect(withoutKeys(value, ["a", "c"])).toEqual({ b: 2 })
    expect(value).toEqual({ a: 1, b: 2, c: 3 })
  })
})
