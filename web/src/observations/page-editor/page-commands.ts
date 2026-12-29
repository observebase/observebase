import type { Node } from "@tiptap/pm/model"
import {
  Plugin,
  Selection,
  TextSelection,
  type EditorState,
  type Transaction,
} from "@tiptap/pm/state"

import { isBlank, isTextRow, rowIdOf } from "./page-rows"

type Dispatch = ((tr: Transaction) => void) | undefined

export function newRowId(): string {
  return `new-${crypto.randomUUID()}`
}

export function findRow(
  doc: Node,
  id: string
): { row: Node; pos: number; index: number } | null {
  let pos = 0
  for (const [index, row] of doc.children.entries()) {
    if (rowIdOf(row) === id) return { row, pos, index }
    pos += row.nodeSize
  }
  return null
}

export function rowOfSelection(state: EditorState): string | null {
  const { $head } = state.selection
  const row = $head.depth > 0 ? $head.node(1) : $head.nodeAfter
  return row === null ? null : rowIdOf(row)
}

function staysAlone(row: Node | null): boolean {
  return row?.attrs.staysAlone === true
}

const piecesWithoutLineBelow = new Set([
  "table",
  "codeBlock",
  "horizontalRule",
  "rawMarkdown",
])

export function needsLineBelow(last: Node | null): boolean {
  return (
    last === null ||
    !isTextRow(last) ||
    staysAlone(last) ||
    piecesWithoutLineBelow.has(last.lastChild?.type.name ?? "")
  )
}

export function wellFormedRows(): Plugin {
  return new Plugin({
    appendTransaction: (transactions, _before, state) => {
      if (!transactions.some((each) => each.docChanged)) return null
      const tr = state.tr
      const seen = new Set<unknown>()
      state.doc.forEach((row, pos) => {
        const id: unknown = row.attrs.id
        if (id === null || seen.has(id)) {
          tr.setNodeMarkup(pos, null, {
            ...row.attrs,
            id: newRowId(),
            ...(isTextRow(row) ? { staysAlone: false } : {}),
          })
        } else seen.add(id)
      })
      if (needsLineBelow(state.doc.lastChild)) {
        const { textRow, paragraph } = state.schema.nodes
        const blank = paragraph?.create()
        if (textRow !== undefined && blank !== undefined) {
          tr.insert(
            tr.doc.content.size,
            textRow.create({ id: newRowId() }, blank)
          )
        }
      }
      return tr.docChanged ? tr : null
    },
  })
}

export function enterInRow(state: EditorState, dispatch: Dispatch): boolean {
  const { $from, empty } = state.selection
  if (!empty || $from.depth !== 2 || $from.parent.content.size > 0) return false
  if ($from.parent.type.name !== "paragraph") return false
  dispatch?.(state.tr.split($from.pos).scrollIntoView())
  return true
}

function withoutRow(tr: Transaction, pos: number, row: Node): Transaction {
  tr.delete(pos, pos + row.nodeSize)
  return tr.setSelection(Selection.near(tr.doc.resolve(pos), -1))
}

export function backspaceAtRowStart(
  state: EditorState,
  dispatch: Dispatch
): boolean {
  const { $from, empty } = state.selection
  if (!empty || $from.depth !== 2) return false
  if ($from.parentOffset > 0 || $from.index(1) > 0) return false
  if ($from.parent.type.name !== "paragraph") return false
  const index = $from.index(0)
  if (index === 0) return false
  const row = $from.node(1)
  const start = $from.before(1)
  if (isBlank(row) && row.childCount === 1) {
    dispatch?.(withoutRow(state.tr, start, row).scrollIntoView())
    return true
  }
  const above = state.doc.child(index - 1)
  if (!isTextRow(above)) return false
  if (isBlank(above) && above.childCount === 1) {
    dispatch?.(state.tr.delete(start - above.nodeSize, start).scrollIntoView())
    return true
  }
  if (staysAlone(above) || staysAlone(row)) {
    dispatch?.(
      state.tr.setSelection(Selection.near(state.doc.resolve(start), -1))
    )
    return true
  }
  const tr = state.tr.join(start)
  const joined = start - 1
  const before = tr.doc.resolve(joined).nodeBefore
  const mergesLines = before?.type.name === "paragraph"
  if (mergesLines) tr.join(joined)
  const caret = mergesLines ? joined - 1 : joined + 1
  dispatch?.(
    tr.setSelection(TextSelection.create(tr.doc, caret)).scrollIntoView()
  )
  return true
}

export function deleteAtRowEnd(
  state: EditorState,
  dispatch: Dispatch
): boolean {
  const { $from, empty } = state.selection
  if (!empty || $from.depth !== 2) return false
  const row = $from.node(1)
  const atEnd =
    $from.index(1) === row.childCount - 1 &&
    $from.parentOffset === $from.parent.content.size
  const next = state.doc.maybeChild($from.index(0) + 1)
  if (!atEnd || next === null || !isTextRow(next)) return false
  if (staysAlone(row) || staysAlone(next)) return true
  const start = $from.after(1) + 2
  if (next.firstChild?.type.name !== "paragraph") return false
  return backspaceAtRowStart(
    state.apply(state.tr.setSelection(TextSelection.create(state.doc, start))),
    dispatch
  )
}

export function openRowAt(tr: Transaction, pos: number): number {
  const $pos = tr.doc.resolve(pos)
  if ($pos.depth === 0) return pos
  const start = $pos.start(1)
  const end = $pos.end(1)
  const row = $pos.node(1)
  if (staysAlone(row)) {
    return pos - start < end - pos ? $pos.before(1) : $pos.after(1)
  }
  const cut =
    $pos.depth === 1
      ? pos
      : $pos.parentOffset === 0 && $pos.parent.content.size > 0
        ? $pos.before(2)
        : $pos.after(2)
  if (cut <= start) return $pos.before(1)
  if (cut >= end) return $pos.after(1)
  tr.split(cut)
  const second = cut + 1
  tr.setNodeAttribute(second, "id", newRowId())
  return second
}

export function moveRow(
  state: EditorState,
  id: string,
  target: number
): Transaction | null {
  const found = findRow(state.doc, id)
  if (found === null) return null
  const { row, pos } = found
  if (target > pos && target < pos + row.nodeSize) return null
  const tr = state.tr
  const at = openRowAt(tr, target)
  const from = tr.mapping.map(pos)
  if (at === from || at === from + row.nodeSize) return null
  tr.delete(from, from + row.nodeSize)
  tr.insert(at > from ? at - row.nodeSize : at, row)
  return tr
}

export function moveRowBy(
  state: EditorState,
  id: string,
  direction: -1 | 1
): Transaction | null {
  const found = findRow(state.doc, id)
  if (found === null) return null
  const neighbour = state.doc.maybeChild(found.index + direction)
  const leavesPage =
    neighbour === null ||
    (direction === 1 &&
      found.index + 1 === state.doc.childCount - 1 &&
      isBlank(neighbour))
  if (leavesPage) return null
  const target =
    direction === -1
      ? found.pos - neighbour.nodeSize
      : found.pos + found.row.nodeSize + neighbour.nodeSize
  return moveRow(state, id, target)
}

export function caretNear(state: EditorState, pos: number): Transaction {
  return state.tr.setSelection(TextSelection.near(state.doc.resolve(pos)))
}

export function removeRow(state: EditorState, id: string): Transaction | null {
  const found = findRow(state.doc, id)
  return found === null ? null : withoutRow(state.tr, found.pos, found.row)
}
