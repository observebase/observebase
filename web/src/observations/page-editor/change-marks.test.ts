import { describe, expect, it, onTestFinished } from "vitest"
import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture } from "@/test/api-fixtures"

import { ChangeMarks, showChanges } from "./change-marks"
import { createPageEditor } from "./create-editor"
import { PageText } from "./page-rows"

function editorWith(markdown: string) {
  const editor = createPageEditor({
    question: { isNeeded: () => false, ask: () => undefined },
    more: [ChangeMarks],
  })
  onTestFinished(() => editor.destroy())
  const text = new PageText(editor.schema)
  const row = text.rowFor(
    fixture(componentSchemas.ObservationBlock, {
      id: "b1",
      kind: "text",
      state: "live",
      run_id: null,
      body: { markdown },
      allowed_actions: ["update"],
    }),
    "b1"
  )
  const { state, view } = editor
  view.dispatch(state.tr.replaceWith(0, state.doc.content.size, row))
  return editor
}

function drawn(now: string, wanted: string) {
  const editor = editorWith(now)
  showChanges(
    editor.view,
    new Map([["b1", { kind: "suggestion", id: "s1", now, wanted }]])
  )
  const { dom } = editor.view
  const textsOf = (tag: string) =>
    [...dom.querySelectorAll(tag)].map((mark) => mark.textContent)
  return {
    editor,
    gone: () => textsOf("del"),
    added: () => textsOf("ins"),
  }
}

describe("a suggested change in the editor", () => {
  it("strikes the words that go and shows those that come", () => {
    const { gone, added } = drawn(
      "# Cause\n\nErrors rose at noon.",
      "# Cause\n\nErrors fell at noon."
    )
    expect(gone()).toEqual(["rose"])
    expect(added()).toEqual(["fell"])
  })

  it("shows a new item in a list", () => {
    const { gone, added } = drawn("- one\n- two", "- one\n- two\n- three")
    expect(gone()).toEqual([])
    expect(added()).toEqual(["three"])
  })

  it("shows a new paragraph and one that goes", () => {
    const { gone, added } = drawn(
      "First here.\n\nCache was cold.",
      "First here.\n\nThe gateway timed out."
    )
    expect(gone()).toEqual(["Cache was cold."])
    expect(added()).toEqual(["The gateway timed out."])
  })

  it("shows a whole line again when only its kind changes", () => {
    const { gone, added } = drawn("# Cause", "## Cause")
    expect(gone()).toEqual(["Cause"])
    expect(added()).toEqual(["Cause"])
  })

  it("shows a changed table as a whole", () => {
    const table = (count: string) =>
      `| Service | Errors |\n| --- | --- |\n| cart | ${count} |`
    const { gone, added } = drawn(table("3"), table("4"))
    expect(gone().join("")).toContain("3")
    expect(added().join("")).toContain("4")
  })

  it("goes away when the person writes in the block", () => {
    const { editor, gone } = drawn("Errors rose.", "Errors fell.")
    expect(gone()).toEqual(["rose."])
    editor.view.dispatch(editor.state.tr.insertText("All ", 2))
    expect(gone()).toEqual([])
  })

  it("never changes the text itself", () => {
    const { editor } = drawn("Errors rose.", "Errors fell.")
    expect(editor.state.doc.textContent).toBe("Errors rose.")
  })
})
