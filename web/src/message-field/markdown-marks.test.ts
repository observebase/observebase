import { describe, expect, it } from "vitest"

import { markdownMarks } from "./markdown-marks"

function seen(text: string) {
  return markdownMarks(text).marks.map((mark) => {
    const words = text.slice(mark.from, mark.to)
    if (mark.kind === "prefix") return [mark.kind, words, mark.label]
    if (mark.kind === "line") return [mark.kind, words, mark.look]
    return [mark.kind, words]
  })
}

describe("markdownMarks", () => {
  it.each([
    ["**bold**", "bold", "**"],
    ["*soft*", "soft", "*"],
    ["`code`", "code", "`"],
    ["~~gone~~", "gone", "~~"],
  ])("formats %s and hides its marks", (text, words, mark) => {
    expect(seen(`a ${text} b`)).toEqual([
      ["words", words],
      ["hidden", mark],
      ["hidden", mark],
    ])
  })

  it("leaves names with underscores, globs and unfinished marks alone", () => {
    expect(seen("http_requests_total 2 * 3 **unfinished `half")).toEqual([])
  })

  it("shows a link by its words", () => {
    expect(seen("[run](https://x.dev/a)")).toEqual([
      ["words", "run"],
      ["hidden", "["],
      ["hidden", "](https://x.dev/a)"],
    ])
  })

  it("numbers and nests list items", () => {
    expect(seen("- one\n  - [x] two\n\n4. four\n9. five")).toEqual([
      ["item", ""],
      ["prefix", "- ", "•"],
      ["item", ""],
      ["prefix", "  - [x] ", "☑"],
      ["item", ""],
      ["prefix", "4. ", "4."],
      ["item", ""],
      ["prefix", "9. ", "5."],
    ])
  })

  it("does not call a line above a dash a heading", () => {
    expect(seen("hello\n-")).toEqual([])
  })

  it("formats headings and quotes by the line", () => {
    expect(seen("## Why\n\n> one\n> two")).toEqual([
      ["line", "## Why", "heading"],
      ["prefix", "## ", null],
      ["line", "> one", "quote"],
      ["prefix", "> ", null],
      ["line", "> two", "quote"],
      ["prefix", "> ", null],
    ])
  })

  it("finds a code block, its language and whether it is closed", () => {
    const text = "```sql\nselect 1\n```\n\n~~~\nopen"
    const { codes } = markdownMarks(text)
    expect(
      codes.map(({ language, closed, code }) => [
        language,
        closed,
        text.slice(code.from, code.to),
      ])
    ).toEqual([
      ["sql", true, "select 1"],
      ["", false, "open"],
    ])
  })
})
