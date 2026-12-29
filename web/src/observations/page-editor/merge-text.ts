import type { Node } from "@tiptap/pm/model"
import type { Transaction } from "@tiptap/pm/state"

import { sequenceDiff } from "@/lib/sequence-diff"

import { isEmptyParagraph } from "./page-rows"
import { splitText } from "./source"

type Hunk<T> = { from: number; to: number; items: T[] }

type Piece = { source: string; gap: string }

function hunksOf<T>(
  before: readonly T[],
  after: readonly T[],
  same: (a: T, b: T) => boolean
): Hunk<T>[] {
  const hunks: Hunk<T>[] = []
  let at = 0
  let open: Hunk<T> | null = null
  for (const { kind, item } of sequenceDiff(before, after, same)) {
    if (kind === "same") {
      open = null
      at += 1
      continue
    }
    if (open === null) {
      open = { from: at, to: at, items: [] }
      hunks.push(open)
    }
    if (kind === "add") open.items.push(item)
    else {
      at += 1
      open.to = at
    }
  }
  return hunks
}

function clash(a: Hunk<Piece>, b: Hunk<Piece>): boolean {
  return a.from === b.from || (a.from < b.to && b.from < a.to)
}

export function mergedText(
  base: string,
  mine: string,
  theirs: string
): string | null {
  const pieces = splitText(base).pieces
  const ours = splitText(mine)
  const same = (a: Piece, b: Piece) => a.source === b.source
  const own = hunksOf<Piece>(pieces, ours.pieces, same)
  const other = hunksOf<Piece>(pieces, splitText(theirs).pieces, same)
  if (own.some((a) => other.some((b) => clash(a, b)))) return null

  const merged: Piece[] = [...pieces]
  for (const { from, to, items } of [...own, ...other].toSorted(
    (a, b) => b.from - a.from || b.to - a.to
  )) {
    merged.splice(from, to - from, ...items)
  }
  if (merged.length === 0) return null
  const body = merged
    .map(({ source, gap }, index) =>
      index === 0 ? source : (gap === "" ? "\n\n" : gap) + source
    )
    .join("")
  const markdown = ours.lead + body + ours.tail
  const read = splitText(markdown).pieces.map(({ source }) => source)
  const wanted = merged.map(({ source }) => source)
  return JSON.stringify(read) === JSON.stringify(wanted) ? markdown : null
}

export function replaceChangedPieces(
  tr: Transaction,
  { row, pos }: { row: Node; pos: number },
  next: Node
) {
  const starts = [pos + 1]
  for (const piece of row.children) {
    starts.push((starts.at(-1) ?? 0) + piece.nodeSize)
  }
  const hunks = hunksOf(row.children, next.children, (a, b) => a.eq(b))
  for (const { from, to, items } of hunks.toReversed()) {
    const gone = row.children.slice(from, to)
    if (items.length === 0 && gone.every(isEmptyParagraph)) continue
    const [start, end] = [starts[from], starts[to]]
    if (start === undefined || end === undefined) continue
    if (items.length === 0) tr.delete(start, end)
    else tr.replaceWith(start, end, items)
  }
}
