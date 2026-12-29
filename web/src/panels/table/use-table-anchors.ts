import { useCallback, type RefObject, useLayoutEffect, useMemo } from "react"

import { drawnColumns, drawnRows } from "@/components/data-grid/grid-dom"
import {
  footerRowId,
  type PanelGridHandle,
} from "@/components/data-grid/panel-grid"

import { rectWithin, surfaceOf, useAnchorPublisher } from "../anchor-layout"
import type { Rect } from "../anchors"
import type { FieldResolver } from "../field-config"
import type { AnchorColumn, AnchorRow, TableAnchorLayout } from "./anchors"
import { cellOf } from "./table-model"
import type { TableRows } from "./use-table-rows"

import type { ColumnView } from "./column-view"
export function useTableAnchors(
  regionRef: RefObject<HTMLDivElement | null>,
  gridRef: RefObject<PanelGridHandle | null>,
  { rows, sorted, page, pageSize, setPage }: TableRows,
  {
    views,
    fields,
    showHeader,
    width,
    height,
  }: {
    views: readonly ColumnView[]
    fields: FieldResolver
    showHeader: boolean
    width: number
    height: number
  }
) {
  const paginate = page !== null
  const rowCells = useMemo(
    () =>
      new Map(
        (paginate ? sorted : rows).map((row) => [
          row.key,
          views.map(({ column }) => cellOf(fields, column, row).text),
        ])
      ),
    [paginate, sorted, rows, views, fields]
  )
  const reveal = useCallback(
    (key: string) => {
      const at = sorted.findIndex((row) => row.key === key)
      if (paginate && at >= 0) setPage(Math.floor(at / pageSize))
      gridRef.current?.reveal(key)
    },
    [sorted, paginate, pageSize, setPage, gridRef]
  )
  const publish = useAnchorPublisher("table")
  const measure = useCallback(() => {
    const region = regionRef.current
    if (region === null) return
    publish(
      tableAnchorLayout(region, {
        body: { width, height },
        views,
        showHeader,
        rowCells,
        reveal,
      })
    )
  }, [regionRef, publish, width, height, views, showHeader, rowCells, reveal])
  useLayoutEffect(measure, [measure])
  return measure
}

function visibleIn(rect: Rect, top: number, bottom: number): boolean {
  const middle = rect.y + rect.height / 2
  return middle >= top && middle <= bottom
}

function spanOf(rects: readonly Rect[]): Pick<Rect, "y" | "height"> | null {
  if (rects.length === 0) return null
  const top = Math.min(...rects.map((rect) => rect.y))
  const bottom = Math.max(...rects.map((rect) => rect.y + rect.height))
  return { y: top, height: bottom - top }
}

function tableAnchorLayout(
  region: HTMLElement,
  {
    body,
    views,
    showHeader,
    rowCells,
    reveal,
  }: {
    body: { width: number; height: number }
    views: readonly ColumnView[]
    showHeader: boolean
    rowCells: ReadonlyMap<string, readonly string[]>
    reveal: (key: string) => void
  }
): TableAnchorLayout {
  const root = surfaceOf(region)
  const area = rectWithin(region, root)
  const headerCells = drawnColumns(region)
  const columnRects = views.flatMap(({ column }) => {
    const cell = headerCells.get(column.key)
    return cell === undefined ? [] : [{ column, rect: rectWithin(cell, root) }]
  })
  const columns: AnchorColumn[] = columnRects.map(({ column, rect }) => ({
    name: column.label,
    left: rect.x,
    width: rect.width,
    dimension: column.type !== "number",
  }))
  const header = showHeader ? spanOf(columnRects.map(({ rect }) => rect)) : null
  const drawnRowElements = drawnRows(region)
  const footerRow = drawnRowElements.get(footerRowId(0))
  const top = header === null ? area.y : header.y + header.height
  const bottom =
    footerRow === undefined
      ? area.y + area.height
      : rectWithin(footerRow, root).y
  const rows: AnchorRow[] = []
  const drawn = new Set<string>()
  for (const [key, element] of drawnRowElements) {
    const cells = rowCells.get(key)
    if (cells === undefined) continue
    const rect = rectWithin(element, root)
    if (!visibleIn(rect, top, bottom)) continue
    drawn.add(key)
    rows.push({ top: rect.y, height: rect.height, cells })
  }
  rows.sort((a, b) => a.top - b.top)
  const elsewhere = Array.from(rowCells).flatMap(([key, cells]) =>
    drawn.has(key) ? [] : [{ key, cells }]
  )
  return {
    body,
    gridBottom: area.y + area.height,
    header,
    columns,
    rows,
    elsewhere,
    reveal,
  }
}
