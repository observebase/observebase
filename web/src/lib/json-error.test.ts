import { describe, expect, it } from "vitest"

import { jsonSyntaxError } from "./json-error"

describe("jsonSyntaxError", () => {
  it.each([
    ['{"a": 1}', null],
    ['  [1, 2.5e-3, -0, true, null, "x\\u00e9\\n"]\n', null],
    ["", { line: 1, column: 1, message: "The JSON is empty." }],
    [
      'x{ "spec": 1 }',
      { line: 1, column: 1, message: "Unexpected character 'x'." },
    ],
    [
      '{\n  "a": 1,\n  b: 2\n}',
      {
        line: 3,
        column: 3,
        message:
          "Unexpected character 'b'. Expected a double-quoted property name.",
      },
    ],
    [
      '{"a" 1}',
      {
        line: 1,
        column: 6,
        message:
          "Unexpected character '1'. Expected a colon after the property name.",
      },
    ],
    [
      '{"a": 1 "b": 2}',
      {
        line: 1,
        column: 9,
        message: "Unexpected character '\"'. Expected a comma or a closing }.",
      },
    ],
    ["[1, 2", { line: 1, column: 6, message: "The JSON ends too soon." }],
    ["[1,]", { line: 1, column: 4, message: "Unexpected character ']'." }],
    [
      '{"a": 1} x',
      {
        line: 1,
        column: 10,
        message: "Unexpected character 'x' after the end of the JSON.",
      },
    ],
    [
      '{"a": "open',
      { line: 1, column: 7, message: "This string is never closed." },
    ],
    [
      '"a\\qb"',
      { line: 1, column: 4, message: "Unknown escape 'q' in a string." },
    ],
    [
      "[01]",
      {
        line: 1,
        column: 3,
        message: "Unexpected character '1'. Expected a comma or a closing ].",
      },
    ],
    [
      "[1.]",
      {
        line: 1,
        column: 4,
        message:
          "Unexpected character ']'. Expected a digit after the decimal point.",
      },
    ],
    [
      '{"a": "x\ty"}',
      {
        line: 1,
        column: 9,
        message: "A string cannot hold a raw tab or control character.",
      },
    ],
  ])("reads %j", (text, error) => {
    expect(jsonSyntaxError(text)).toEqual(error)
  })

  it("reports a very deep nesting instead of throwing", () => {
    const error = jsonSyntaxError("[".repeat(20000))
    expect(error).not.toBeNull()
    expect(error?.message).toBe("The JSON is nested too deeply.")
  })

  it("accepts nesting up to the limit", () => {
    expect(jsonSyntaxError("[".repeat(512) + "]".repeat(512))).toBeNull()
  })

  it("agrees with JSON.parse on what is valid", () => {
    const samples = [
      "{}",
      "[]",
      "0",
      "-1.5E+2",
      '"\\ud83d"',
      '{"a":[{"b":null}]}',
      "{,}",
      "[1 2]",
      "tru",
      "nul",
      "'a'",
      "{'a':1}",
      "1e",
      '"\\u12"',
      '"a\tb"',
      '"a\u0001b"',
    ]
    for (const sample of samples) {
      let valid = true
      try {
        JSON.parse(sample)
      } catch {
        valid = false
      }
      expect(jsonSyntaxError(sample) === null).toBe(valid)
    }
  })
})
