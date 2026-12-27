import { Extension } from "@tiptap/core"
import { Fragment, Slice, type Node } from "@tiptap/pm/model"
import {
  NodeSelection,
  Plugin,
  TextSelection,
  type EditorState,
  type Transaction,
} from "@tiptap/pm/state"
import { Decoration, DecorationSet } from "@tiptap/pm/view"

import { newRowId } from "./page-commands"
import { isBlank, isTextRow } from "./page-rows"

const emptyPageHint = "Write here, or add a block from the bar below"
const aboveEditorKeys = 1000
const hintClass =
  "before:pointer-events-none before:float-left before:h-0 before:text-muted-foreground before:content-[attr(data-hint)]"

export function textBesideObject(
  state: EditorState,
  text: string
): Transaction | null {
  const { selection, schema } = state
  if (!(selection instanceof NodeSelection)) return null
  if (selection.node.type.name !== "objectRow") return null
  const { textRow, paragraph } = schema.nodes
  if (textRow === undefined || paragraph === undefined) return null
  const row = textRow.create(
    { id: newRowId() },
    paragraph.create(null, text === "" ? null : schema.text(text))
  )
  const tr = state.tr.insert(selection.to, row)
  return tr
    .setSelection(TextSelection.create(tr.doc, selection.to + 2 + text.length))
    .scrollIntoView()
}

export function piecesOnly(slice: Slice): Slice {
  const { content, openStart, openEnd } = slice
  const rows = content.content
  if (!rows.some((node) => node.type.spec.group === "row")) return slice
  const pieces = rows.flatMap((row): readonly Node[] =>
    isTextRow(row) ? row.children : []
  )
  return new Slice(
    Fragment.from(pieces),
    Math.max(0, openStart - 1),
    Math.max(0, openEnd - 1)
  )
}

function emptyPageHintIn({ doc }: EditorState): DecorationSet | null {
  const first = doc.firstChild
  if (first === null || doc.childCount > 1 || !isBlank(first)) return null
  return DecorationSet.create(doc, [
    Decoration.node(1, 1 + first.child(0).nodeSize, {
      class: hintClass,
      "data-hint": emptyPageHint,
    }),
  ])
}

export const PageTyping = Extension.create({
  name: "pageTyping",
  priority: aboveEditorKeys,
  addProseMirrorPlugins: () => [
    new Plugin({
      props: {
        decorations: emptyPageHintIn,
        transformPasted: piecesOnly,
        handleTextInput: (view, _from, _to, text) => {
          const tr = textBesideObject(view.state, text)
          if (tr !== null) view.dispatch(tr)
          return tr !== null
        },
        handleKeyDown: (view, event) => {
          if (event.key !== "Enter") return false
          const tr = textBesideObject(view.state, "")
          if (tr !== null) view.dispatch(tr)
          return tr !== null
        },
      },
    }),
  ],
})
