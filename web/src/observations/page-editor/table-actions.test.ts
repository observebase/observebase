import { TextSelection } from "@tiptap/pm/state"
import { afterAll, beforeEach, expect, it } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture } from "@/test/api-fixtures"

import { createPageEditor } from "./create-editor"
import { PageText } from "./page-rows"
import { editTable, tableEditsAt } from "./table-actions"

const editor = createPageEditor({
  question: { isNeeded: () => false, ask: () => undefined },
})
const text = new PageText(editor.schema)

afterAll(() => editor.destroy())

beforeEach(() => {
  const rows = ["| A | B |\n| --- | --- |\n| c | d |", "Words"].map(
    (markdown, index) => {
      const id = `b${index}`
      const block = fixture(componentSchemas.ObservationBlock, {
        id,
        kind: "text",
        state: "live",
        run_id: null,
        agent_text: false,
        body: { markdown },
        allowed_actions: ["update"],
      })
      return text.rowFor(block, id)
    }
  )
  const { state, view } = editor
  view.dispatch(state.tr.replaceWith(0, state.doc.content.size, rows))
})

function clickOn(words: string) {
  const { state, view } = editor
  let at = -1
  state.doc.descendants((node, pos) => {
    if (node.isText && node.text === words) at = pos
  })
  view.dispatch(state.tr.setSelection(TextSelection.create(state.doc, at)))
}

function cells(): string[][] {
  const table = editor.state.doc.child(0).child(0)
  return table.children.map((row) =>
    row.children.map((cell) => `${cell.type.name[5] ?? ""}${cell.textContent}`)
  )
}

it("offers table edits only for the block whose table holds the caret", () => {
  clickOn("Words")
  expect(tableEditsAt(editor.state, "b0")).toEqual([])
  expect(tableEditsAt(editor.state, "b1")).toEqual([])
  clickOn("d")
  expect(tableEditsAt(editor.state, "b0")).toHaveLength(4)
  expect(tableEditsAt(editor.state, "b1")).toEqual([])
})

it("adds and deletes rows and columns, and keeps the header and the last column", () => {
  clickOn("A")
  expect(tableEditsAt(editor.state, "b0")).not.toContain("deleteRow")
  editTable(editor, "addRow")
  editTable(editor, "addColumn")
  expect(cells()).toEqual([
    ["HA", "H", "HB"],
    ["C", "C", "C"],
    ["Cc", "C", "Cd"],
  ])
  clickOn("d")
  editTable(editor, "deleteRow")
  clickOn("B")
  editTable(editor, "deleteColumn")
  clickOn("A")
  editTable(editor, "deleteColumn")
  expect(cells()).toEqual([["H"], ["C"]])
  expect(tableEditsAt(editor.state, "b0")).toEqual(["addRow", "addColumn"])
})
