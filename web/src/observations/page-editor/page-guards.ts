import type { Node } from "@tiptap/pm/model"
import {
  Plugin,
  TextSelection,
  type EditorState,
  type Transaction,
} from "@tiptap/pm/state"
import type { EditorView } from "@tiptap/pm/view"

import { isTextRow, rowIdOf } from "./page-rows"

const allowedKey = "removalAllowed"

type GoneRow = { row: Node; landsIn: Node | null }

export function allowRemoval(tr: Transaction): Transaction {
  return tr.setMeta(allowedKey, true)
}

function goneRows(tr: Transaction): GoneRow[] {
  const present = new Set(tr.doc.children.map(rowIdOf))
  const gone: GoneRow[] = []
  tr.before.forEach((row, pos) => {
    if (present.has(rowIdOf(row))) return
    const from = tr.mapping.map(pos + 1, 1)
    const to = tr.mapping.map(pos + row.nodeSize - 1, -1)
    const survives = isTextRow(row) && from < to
    const $from = tr.doc.resolve(from)
    gone.push({
      row,
      landsIn: survives && $from.depth > 0 ? $from.node(1) : null,
    })
  })
  return gone
}

function deleteApart(state: EditorState): Transaction {
  const { from, to } = state.selection
  const tr = state.tr
  const pieces: { from: number; to: number }[] = []
  state.doc.forEach((row, pos) => {
    const end = pos + row.nodeSize
    if (end <= from || pos >= to) return
    const whole = from <= pos + 1 && to >= end - 1
    pieces.push(
      whole || !isTextRow(row)
        ? { from: pos, to: end }
        : { from: Math.max(from, pos + 1), to: Math.min(to, end - 1) }
    )
  })
  for (const piece of pieces.toReversed()) tr.delete(piece.from, piece.to)
  const caret = Math.min(tr.mapping.map(from, -1), tr.doc.content.size)
  return tr.setSelection(TextSelection.near(tr.doc.resolve(caret)))
}

function reachesLoneRow({ selection, doc }: EditorState): boolean {
  const { $from, $to } = selection
  if ($from.depth === 0 || $to.depth === 0) return false
  if ($from.index(0) === $to.index(0)) return false
  return [$from, $to].some(
    ($pos) => doc.child($pos.index(0)).attrs.staysAlone === true
  )
}

function deleteLoneSelection(view: EditorView): boolean {
  if (!reachesLoneRow(view.state)) return false
  view.dispatch(deleteApart(view.state))
  return true
}

export function keepLoneRowsApart(): Plugin {
  return new Plugin({
    props: {
      handleTextInput: (view, _from, _to, text) => {
        if (!deleteLoneSelection(view)) return false
        view.dispatch(view.state.tr.insertText(text).scrollIntoView())
        return true
      },
      handleKeyDown: (view, event) =>
        (event.key === "Backspace" || event.key === "Delete") &&
        deleteLoneSelection(view),
      handlePaste: (view) => {
        deleteLoneSelection(view)
        return false
      },
      handleDOMEvents: {
        cut: (view) => {
          if (reachesLoneRow(view.state)) {
            queueMicrotask(() => deleteLoneSelection(view))
          }
          return false
        },
      },
    },
    filterTransaction: (tr) =>
      !tr.docChanged ||
      goneRows(tr).every(
        ({ row, landsIn }) =>
          landsIn === null ||
          !(row.attrs.staysAlone === true || landsIn.attrs.staysAlone === true)
      ),
  })
}

export function askBeforeRemoval(
  needsQuestion: (row: Node) => boolean,
  ask: (rows: Node[], tr: Transaction) => void
): Plugin {
  return new Plugin({
    filterTransaction: (tr) => {
      if (!tr.docChanged) return true
      if (tr.getMeta(allowedKey) === true) return true
      if (tr.getMeta("history$") !== undefined) return true
      if (tr.getMeta("addToHistory") === false) return true
      const asked = goneRows(tr)
        .filter(({ landsIn }) => landsIn === null)
        .map(({ row }) => row)
        .filter(needsQuestion)
      if (asked.length === 0) return true
      ask(asked, tr)
      return false
    },
  })
}
