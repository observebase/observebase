import { describe, expect, it } from "vitest"

import { cleanText, lineRule, textError, textRule } from "./user-text"

describe("cleanText", () => {
  it("trims spaces, zero-width and joiner characters from both ends only", () => {
    expect(cleanText("​  Hello‍world  ﻿")).toBe("Hello‍world")
    expect(cleanText("　")).toBe("")
  })
})

describe("textError", () => {
  const title = lineRule(10)
  const body = textRule(10)

  it.each([
    ["Fine", title, null],
    ["  Fine  ", title, null],
    ["Line\nbreak", body, null],
    ["Tab\there", body, null],
    ["", title, "Title must not be empty; enter 1 to 10 characters."],
    ["   ", title, "Title must not be empty; enter 1 to 10 characters."],
    [
      "​⠀",
      title,
      "Title has no visible character; enter 1 to 10 characters of visible text.",
    ],
    [
      "Line\nbreak",
      title,
      "Title must be one line without control characters; remove line breaks, tabs and other control characters.",
    ],
    [
      "Bell\u0007",
      body,
      "Title must not contain control characters other than line breaks and tabs; remove them.",
    ],
    [
      "a‮b",
      title,
      "Title must not contain bidirectional override characters (U+202A to U+202E, U+2066 to U+2069); remove them.",
    ],
    [
      "a​b",
      title,
      "Title must not contain zero-width or hidden characters; remove them.",
    ],
    [
      "a\u{e0041}",
      body,
      "Title must not contain zero-width or hidden characters; remove them.",
    ],
    ["Eleven char", title, "Title must be at most 10 characters; shorten it."],
  ])("checks %j", (raw, rule, error) => {
    expect(textError("Title", raw, rule)).toBe(error)
  })

  it("allows zero-width characters in multi-line text and tag sequences in a flag", () => {
    expect(textError("Note", "a​b", body)).toBeNull()
    const scotland =
      "\u{1f3f4}\u{e0067}\u{e0062}\u{e0073}\u{e0063}\u{e0074}\u{e007f}"
    expect(textError("Note", scotland, textRule(20))).toBeNull()
  })
})
