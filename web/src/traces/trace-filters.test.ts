import { describe, expect, it } from "vitest"

import { attributeFilter, withDurationBounds } from "./search-query"

describe("a condition added to a TraceQL query", () => {
  it.each([
    [
      "a route with a parameter",
      '{ name = "GET /users/{id}" }',
      '{ name = "GET /users/{id}" && duration >= 1s }',
    ],
    [
      "a brace in a raw string",
      "{ span.route =~ `/a{2}/.*` } | count() > 1",
      "{ span.route =~ `/a{2}/.*` && duration >= 1s } | count() > 1",
    ],
    [
      "an escaped quote",
      '{ name = "say \\"}\\"" }',
      '{ name = "say \\"}\\"" && duration >= 1s }',
    ],
    [
      "alternatives",
      '{ status = error || name = "a" }',
      '{ (status = error || name = "a") && duration >= 1s }',
    ],
    [
      "bars inside a string",
      '{ name = "a || b" }',
      '{ name = "a || b" && duration >= 1s }',
    ],
    ["no closing brace", '{ name = "}"', null],
  ])("keeps %s", (_, query, expected) => {
    expect(withDurationBounds(query, "1s", undefined)).toBe(expected)
  })

  it("narrows a search from the fields on a route with a parameter", () => {
    expect(
      attributeFilter("tempo", { span: "GET /users/{id}" }, "kind", "SERVER")
    ).toEqual({ q: '{name = "GET /users/{id}" && kind = server}' })
  })
})
