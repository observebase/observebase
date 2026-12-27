import { NodeSelection, TextSelection } from "@tiptap/pm/state"
import { afterAll, expect, it } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture } from "@/test/api-fixtures"

import { createPageEditor } from "./create-editor"
import { insertPiece, type PieceKind } from "./insert-piece"
import { isTextRow, PageText } from "./page-rows"

const editor = createPageEditor({
  question: { isNeeded: () => false, ask: () => undefined },
})
const text = new PageText(editor.schema)

afterAll(() => editor.destroy())

function show(...markdown: (string | null)[]) {
  const rows = markdown.map((each, index) => {
    const id = `b${index}`
    if (each === null) return editor.schema.node("objectRow", { id })
    if (each === "") return text.blankRow(id)
    const block = fixture(componentSchemas.ObservationBlock, {
      id,
      kind: "text",
      state: "live",
      run_id: null,
      agent_text: false,
      body: { markdown: each },
      allowed_actions: ["update"],
    })
    return text.rowFor(block, id)
  })
  const { state, view } = editor
  view.dispatch(state.tr.replaceWith(0, state.doc.content.size, rows))
}

function insert(kind: PieceKind, hasCursor = true) {
  const tr = insertPiece(editor.state, kind, hasCursor)
  if (tr === null) throw new Error("nothing was inserted")
  editor.view.dispatch(tr)
}

function type(words: string) {
  editor.view.dispatch(editor.state.tr.insertText(words))
}

function rows(): string[] {
  return editor.state.doc.children.map((row) =>
    isTextRow(row) ? text.markdownOf(row) : "block"
  )
}

it("adds a piece below the text with the cursor, ready to type in", () => {
  show("One\n\nTwo")
  const { state, view } = editor
  view.dispatch(state.tr.setSelection(TextSelection.create(state.doc, 3)))
  insert("heading2")
  type("Next steps")
  expect(rows()).toEqual(["One\n\n## Next steps\n\nTwo"])
})

it("turns the empty line with the cursor into the piece", () => {
  show("One", "")
  const { state, view } = editor
  view.dispatch(state.tr.setSelection(TextSelection.atEnd(state.doc)))
  insert("bullets")
  type("Roll back")
  expect(rows()).toEqual(["One", "- Roll back"])
})

it("adds at the end of a page that has no cursor", () => {
  show("One", null, "")
  insert("checklist", false)
  type("Check it")
  expect(rows()).toEqual(["One", "block", "- [ ] Check it"])
})

it("adds below a panel that is selected", () => {
  show(null, "Below")
  const { state, view } = editor
  view.dispatch(state.tr.setSelection(NodeSelection.create(state.doc, 0)))
  insert("quote")
  type("They said")
  expect(rows()).toEqual(["block", "> They said", "Below"])
})

it("leaves a line to write on below a table and a divider", () => {
  show("")
  insert("table", false)
  type("Route")
  expect(editor.state.doc.childCount).toBe(2)
  insert("divider")
  type("After")
  expect(rows()[0]).toMatch(/^\| Route[^]*\n\n---\n\nAfter$/)
})
