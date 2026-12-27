import type { EditorView } from "@tiptap/pm/view"

import { isTextRow, rowIdOf } from "./page-rows"

type Rect = Pick<DOMRect, "left" | "top" | "width" | "height">

export type Cut = { pos: number; y: number }

export type DropRow = {
  id: string
  pos: number
  end: number
  rect: Rect
  cuts: readonly Cut[]
}

export type DropPlace = { pos: number; line: Rect }

const lineWidth = 2
const besideGap = 9
const betweenGap = 9

function holds(rect: Rect, point: { x: number; y: number }): boolean {
  return (
    point.x >= rect.left &&
    point.x <= rect.left + rect.width &&
    point.y >= rect.top &&
    point.y <= rect.top + rect.height
  )
}

export function dropPlace(
  rows: readonly DropRow[],
  point: { x: number; y: number },
  draggedId: string,
  pageWidth: number
): DropPlace | null {
  const hit = rows.find((row) => holds(row.rect, point))
  if (hit === undefined || hit.id === draggedId) return null
  const { left, top, width, height } = hit.rect
  if (width < pageWidth * 0.95) {
    const after = point.x > left + width / 2
    const x = after ? left + width + besideGap : left - besideGap
    return {
      pos: after ? hit.end : hit.pos,
      line: { left: x - lineWidth / 2, top, width: lineWidth, height },
    }
  }
  const edges: Cut[] = [
    { pos: hit.pos, y: top - betweenGap },
    ...hit.cuts,
    { pos: hit.end, y: top + height + betweenGap },
  ]
  const nearest = edges.reduce((best, edge) =>
    Math.abs(edge.y - point.y) < Math.abs(best.y - point.y) ? edge : best
  )
  return {
    pos: nearest.pos,
    line: {
      left,
      top: nearest.y - lineWidth / 2,
      width,
      height: lineWidth,
    },
  }
}

export function dropRows(view: EditorView): DropRow[] {
  const rows: DropRow[] = []
  view.state.doc.forEach((row, pos) => {
    const element = view.nodeDOM(pos)
    if (!(element instanceof HTMLElement)) return
    const cuts: Cut[] = []
    if (isTextRow(row) && row.attrs.staysAlone !== true) {
      let above: DOMRect | null = null
      row.forEach((_, offset) => {
        const at = pos + 1 + offset
        const child = view.nodeDOM(at)
        if (!(child instanceof HTMLElement)) return
        const rect = child.getBoundingClientRect()
        if (above !== null)
          cuts.push({ pos: at, y: (above.bottom + rect.top) / 2 })
        above = rect
      })
    }
    rows.push({
      id: rowIdOf(row),
      pos,
      end: pos + row.nodeSize,
      rect: element.getBoundingClientRect(),
      cuts,
    })
  })
  return rows
}
