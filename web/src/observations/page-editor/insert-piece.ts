import type { JSONContent } from "@tiptap/core"
import {
  TextSelection,
  type EditorState,
  type Transaction,
} from "@tiptap/pm/state"

import type { KeptPage } from "./kept-pages"
import { openRowAt } from "./page-commands"
import { rowIdOf } from "./page-rows"
import { textBesideObject } from "./page-typing"

export type PieceKind =
  | "bullets"
  | "numbers"
  | "checklist"
  | "heading1"
  | "heading2"
  | "heading3"
  | "table"
  | "quote"
  | "code"
  | "divider"

const emptyLine: JSONContent = { type: "paragraph" }

function tableRow(cell: "tableHeader" | "tableCell"): JSONContent {
  return {
    type: "tableRow",
    content: [1, 2, 3].map(() => ({ type: cell, content: [emptyLine] })),
  }
}

function listOf(list: string, item: string): JSONContent {
  return { type: list, content: [{ type: item, content: [emptyLine] }] }
}

const pieces: Record<PieceKind, JSONContent> = {
  bullets: listOf("bulletList", "listItem"),
  numbers: listOf("orderedList", "listItem"),
  checklist: listOf("taskList", "taskItem"),
  heading1: { type: "heading", attrs: { level: 1 } },
  heading2: { type: "heading", attrs: { level: 2 } },
  heading3: { type: "heading", attrs: { level: 3 } },
  table: {
    type: "table",
    content: [
      tableRow("tableHeader"),
      tableRow("tableCell"),
      tableRow("tableCell"),
    ],
  },
  quote: { type: "blockquote", content: [emptyLine] },
  code: { type: "codeBlock" },
  divider: { type: "horizontalRule" },
}

function insertBesideText(
  tr: Transaction,
  kind: PieceKind
): Transaction | null {
  const { $to } = tr.selection
  if ($to.depth < 2) return null
  const { schema } = tr.doc.type
  const line = $to.node(2)
  const isEmptyLine =
    line.type.name === "paragraph" && line.content.size === 0
  const from = isEmptyLine ? $to.before(2) : $to.after(2)
  const piece = schema.nodeFromJSON(pieces[kind])
  const endsRow = $to.after(2) === $to.end(1)
  const nodes =
    kind === "divider" && endsRow
      ? [piece, schema.nodeFromJSON(emptyLine)]
      : [piece]
  tr.replaceWith(from, $to.after(2), nodes)
  const inside = kind === "divider" ? from + piece.nodeSize : from
  return tr
    .setSelection(TextSelection.near(tr.doc.resolve(inside + 1)))
    .scrollIntoView()
}

export function insertPiece(
  state: EditorState,
  kind: PieceKind,
  hasCursor: boolean
): Transaction | null {
  const tr = hasCursor
    ? (textBesideObject(state, "") ?? state.tr)
    : state.tr.setSelection(TextSelection.atEnd(state.doc))
  return insertBesideText(tr, kind)
}

export async function makeRoom({
  session,
  hasCursor,
}: Pick<KeptPage, "session" | "hasCursor">): Promise<number> {
  const { editor } = session
  const tr = editor.state.tr
  const at = openRowAt(
    tr,
    hasCursor ? tr.selection.to : tr.doc.content.size
  )
  if (tr.docChanged) editor.view.dispatch(tr)
  const above = editor.state.doc.resolve(at).nodeBefore
  return session.positionAfter(above === null ? null : rowIdOf(above))
}
