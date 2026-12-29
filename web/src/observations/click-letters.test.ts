import { describe, expect, it } from "vitest"

import { positionAfterLetters } from "./click-letters"
import { textDiffSchema } from "./page-editor/text-diff"

const doc = textDiffSchema.nodeFromJSON({
  type: "blockquote",
  content: [
    { type: "paragraph", content: [{ type: "text", text: "Errors rose" }] },
    { type: "paragraph", content: [{ type: "text", text: "at noon" }] },
  ],
})

function textBefore(letters: number): string {
  return doc.textBetween(0, positionAfterLetters(doc, letters), "|")
}

describe("positionAfterLetters", () => {
  it("counts letters across lines and ignores the space between words", () => {
    expect(textBefore(0)).toBe("")
    expect(textBefore(7)).toBe("Errors r")
    expect(textBefore(12)).toBe("Errors rose|at")
  })

  it("goes to the end when there are fewer letters", () => {
    expect(positionAfterLetters(doc, 99)).toBe(doc.content.size)
  })
})
