import type { Node } from "@tiptap/pm/model"

import type { components } from "@/api/schema.gen"

import type { BlockWidth } from "../block-rows"
import { heightOf, isTextRow, rowIdOf, widthOf } from "./page-rows"

export type EditBody = components["schemas"]["EditObservationRequest"]
type LayoutItem = NonNullable<EditBody["layout"]>[number]
type Change = EditBody["changes"][number]

export type SavedRow = {
  blockId: string
  version: number
  markdown: string | null
  width: BlockWidth
  height: number | null
}

export type SavedPage = {
  rows: ReadonlyMap<string, SavedRow>
  order: readonly string[]
}

export type RowText = { rowId: string; markdown: string }

export type PageEdits = {
  changes: Change[]
  changedRows: string[]
  texts: RowText[]
  layout: LayoutItem[] | null
  order: string[]
}

type Input = {
  doc: Node
  saved: SavedPage
  textOf: (row: Node) => string
  typingIn: string | null
  isHeld: (rowId: string, markdown: string) => boolean
  mayRemove: boolean
}

function resized(row: Node, saved: SavedRow): Omit<LayoutItem, "id"> {
  return {
    ...(widthOf(row) === saved.width ? {} : { width: widthOf(row) }),
    ...(heightOf(row) === saved.height ? {} : { height: heightOf(row) }),
  }
}

export function editsFor({
  doc,
  saved,
  textOf,
  typingIn,
  isHeld,
  mayRemove,
}: Input): PageEdits {
  const updates: Change[] = []
  const adds: Change[] = []
  const updated: RowText[] = []
  const added: RowText[] = []
  const kept: Node[] = []
  const nameOf = (rowId: string) => saved.rows.get(rowId)?.blockId ?? rowId

  for (const row of doc.children) {
    const rowId = rowIdOf(row)
    const before = saved.rows.get(rowId)
    if (!isTextRow(row)) {
      if (before !== undefined) kept.push(row)
      continue
    }
    const markdown = textOf(row)
    const held = isHeld(rowId, markdown)
    if (markdown.trim() === "") {
      if (before !== undefined && (held || rowId === typingIn)) kept.push(row)
      continue
    }
    if (before === undefined) {
      if (held) continue
      const above = kept.at(-1)
      adds.push({
        action: "add",
        temp_id: rowId,
        kind: "text",
        body: { markdown },
        width: widthOf(row),
        ...(above === undefined
          ? { position: 0 }
          : { after: nameOf(rowIdOf(above)) }),
      })
      added.push({ rowId, markdown })
    } else if (markdown !== before.markdown && !held) {
      updates.push({
        action: "update",
        id: before.blockId,
        version: before.version,
        body: { markdown },
      })
      updated.push({ rowId, markdown })
    }
    kept.push(row)
  }

  const order = kept.map(rowIdOf)
  const present = new Set(order)
  const gone = saved.order.filter((rowId) => !present.has(rowId))
  const removes = mayRemove
    ? gone.flatMap((rowId): Change[] => {
        const row = saved.rows.get(rowId)
        return row === undefined
          ? []
          : [{ action: "remove", id: row.blockId, version: row.version }]
      })
    : []

  const expected = saved.order.filter((rowId) => present.has(rowId))
  for (const { rowId } of added) {
    const above = order[order.indexOf(rowId) - 1]
    expected.splice(
      above === undefined ? 0 : expected.indexOf(above) + 1,
      0,
      rowId
    )
  }
  const items = kept.map((row): LayoutItem => {
    const before = saved.rows.get(rowIdOf(row))
    return {
      id: nameOf(rowIdOf(row)),
      ...(before === undefined ? {} : resized(row, before)),
    }
  })
  const arranged =
    expected.join() !== order.join() ||
    items.some((item) => "width" in item || "height" in item)

  return {
    changes: [...updates, ...adds, ...removes],
    changedRows: [
      ...[...updated, ...added].map(({ rowId }) => rowId),
      ...(mayRemove ? gone : []),
    ],
    texts: [...updated, ...added],
    layout: arranged ? items : null,
    order,
  }
}
