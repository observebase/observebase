import { describe, expect, it, vi } from "vitest"
import * as z from "zod/mini"

import {
  isOneOf,
  isRecord,
  keysOf,
  onlyUnknownMembers,
  parseJson,
  parsePayload,
  validItems,
} from "./parse"

const point = z.strictObject({ x: z.number(), y: z.number() })

describe("parseJson", () => {
  it.each([
    ["a missing value", null],
    ["an undefined value", undefined],
    ["text that is not JSON", "{x:"],
    ["JSON of the wrong shape", '{"x":"1","y":2}'],
  ])("falls back on %s", (_, text) => {
    expect(parseJson(point, text, "fallback")).toBe("fallback")
  })

  it("returns the parsed value when it matches the schema", () => {
    expect(parseJson(point, '{"x":1,"y":2}', null)).toEqual({ x: 1, y: 2 })
  })
})

describe("parsePayload", () => {
  const payload = z.strictObject({
    id: z.string(),
    items: z.array(z.strictObject({ name: z.string() })),
    either: z.union([z.strictObject({ a: z.number() }), z.literal("none")]),
  })

  it("returns a matching payload unchanged", () => {
    const text = '{"id":"1","items":[],"either":"none"}'
    expect(parsePayload(payload, text, null)).toEqual({
      id: "1",
      items: [],
      either: "none",
    })
  })

  it("drops members the document does not declare, at any depth and inside unions", () => {
    vi.spyOn(console, "warn").mockImplementation(() => {})
    const text = JSON.stringify({
      id: "1",
      extra: true,
      items: [{ name: "a", more: 1 }],
      either: { a: 2, b: 3 },
    })
    expect(parsePayload(payload, text, null)).toEqual({
      id: "1",
      items: [{ name: "a" }],
      either: { a: 2 },
    })
  })

  it.each([
    ["a missing value", null],
    ["text that is not JSON", "nope"],
    ["a payload with a wrong type", '{"id":1,"items":[],"either":"none"}'],
    ["a payload missing a member", '{"items":[],"either":"none","x":1}'],
  ])("falls back on %s", (_, text) => {
    expect(parsePayload(payload, text, "fallback")).toBe("fallback")
  })
})

describe("onlyUnknownMembers", () => {
  it("is true only when every issue is an unknown member", () => {
    const unknown = z.safeParse(point, { x: 1, y: 2, z: 3 })
    const wrong = z.safeParse(point, { x: "1", y: 2, z: 3 })
    expect(unknown.success).toBe(false)
    expect(onlyUnknownMembers(unknown.error?.issues ?? [])).toBe(true)
    expect(onlyUnknownMembers(wrong.error?.issues ?? [])).toBe(false)
  })
})

describe("isRecord", () => {
  it.each([
    [{}, true],
    [{ a: 1 }, true],
    [[], false],
    [null, false],
    ["text", false],
    [1, false],
    [undefined, false],
  ])("isRecord(%j) is %s", (value, expected) => {
    expect(isRecord(value)).toBe(expected)
  })
})

describe("validItems", () => {
  it("keeps the items that match and drops the rest", () => {
    const items = validItems(z.string())
    expect(z.parse(items, ["a", 1, "b", null])).toEqual(["a", "b"])
  })

  it("refuses a value that is not a list", () => {
    expect(z.safeParse(validItems(z.string()), "a").success).toBe(false)
  })
})

describe("isOneOf", () => {
  const sizes = ["s", "m", "l"] as const

  it.each([
    ["m", true],
    ["xl", false],
    [1, false],
    [undefined, false],
  ])("isOneOf(sizes, %j) is %s", (value, expected) => {
    expect(isOneOf(sizes, value)).toBe(expected)
  })
})

describe("keysOf", () => {
  it("lists a record's own keys", () => {
    expect(keysOf({ a: 1, b: undefined, c: null })).toEqual(["a", "b", "c"])
  })
})
