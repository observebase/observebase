import type { CellMouseOverEvent, RowClassRules } from "ag-grid-community"
import { useCallback, useLayoutEffect, useMemo, useRef } from "react"

import type { GridLine } from "./lines"

const highlightClass = "bg-selection!"
const selectedClass = "row-selected"

export function useRowHighlight<T>(
  highlightedRowId: string | null,
  selectedRowIds: ReadonlySet<string> | undefined,
  onHighlightRow: ((rowId: string | null) => void) | undefined
) {
  const highlightRef = useRef(onHighlightRow)
  useLayoutEffect(() => {
    highlightRef.current = onHighlightRow
  })
  const rowClassRules = useMemo<RowClassRules<GridLine<T>>>(
    () => ({
      [highlightClass]: ({ node }) =>
        highlightedRowId !== null && node.id === highlightedRowId,
      [selectedClass]: ({ node }) =>
        node.id !== undefined && selectedRowIds?.has(node.id) === true,
    }),
    [highlightedRowId, selectedRowIds]
  )
  const highlight = useCallback(
    (id: string | null) => highlightRef.current?.(id),
    []
  )
  const onCellMouseOver = useCallback(
    (event: CellMouseOverEvent<GridLine<T>>) =>
      highlight(event.node.id ?? null),
    [highlight]
  )
  return { rowClassRules, highlight, onCellMouseOver }
}
