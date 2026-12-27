import { Fragment, Slice } from "@tiptap/pm/model"
import { afterAll, afterEach, describe, expect, it } from "vitest"

import { createPageEditor } from "./create-editor"
import { piecesOnly } from "./page-typing"

const editor = createPageEditor({
  question: { isNeeded: () => false, ask: () => undefined },
})
const { schema } = editor

afterEach(() => editor.commands.clearContent())
afterAll(() => editor.destroy())

function row(id: string, words: string) {
  return schema.node("textRow", { id, staysAlone: true }, [
    schema.node("paragraph", null, [schema.text(words)]),
  ])
}

describe("pasting rows that were copied from a page", () => {
  it("brings their text and leaves the blocks and the rows behind", () => {
    const copied = new Slice(
      Fragment.from([
        row("a", "One"),
        schema.node("objectRow", { id: "p" }),
        row("b", "Two"),
      ]),
      2,
      2
    )
    const pasted = piecesOnly(copied)
    expect(pasted.content.content.map(({ type }) => type.name)).toEqual([
      "paragraph",
      "paragraph",
    ])
    expect([pasted.openStart, pasted.openEnd]).toEqual([1, 1])
  })

  it("leaves a copy from inside one line of text alone", () => {
    const words = new Slice(Fragment.from(schema.text("words")), 0, 0)
    expect(piecesOnly(words)).toBe(words)
  })
})
