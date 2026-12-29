import type { GridApi } from "ag-grid-community"
import { useCallback, useEffect, useRef, type RefObject } from "react"

import type { DataGridRemoval } from "./data-grid"
import { drawnRows } from "./grid-dom"

export function useFocusAfterRemoving<T>(
  containerRef: RefObject<HTMLElement | null>,
  apiRef: RefObject<GridApi<T> | null>,
  focusAfterRemoving: DataGridRemoval | null
): () => void {
  const removingId = focusAfterRemoving?.rowId ?? null
  const removingControl = focusAfterRemoving?.control ?? null
  const removingRef = useRef<(DataGridRemoval & { rowIndex: number }) | null>(
    null
  )
  useEffect(() => {
    const api = apiRef.current
    const rowIndex =
      removingId === null || api === null || api.isDestroyed()
        ? null
        : (api.getRowNode(removingId)?.rowIndex ?? null)
    removingRef.current =
      removingId === null || removingControl === null || rowIndex === null
        ? null
        : { rowId: removingId, control: removingControl, rowIndex }
  }, [apiRef, removingId, removingControl])
  return useCallback(() => {
    const removing = removingRef.current
    const api = apiRef.current
    const container = containerRef.current
    if (removing === null || api === null || container === null) return
    if (api.isDestroyed() || api.getRowNode(removing.rowId) !== undefined) {
      return
    }
    removingRef.current = null
    const active = container.ownerDocument.activeElement
    const focusIsFree =
      active === null ||
      active === container.ownerDocument.body ||
      container.contains(active)
    const count = api.getDisplayedRowCount()
    if (!focusIsFree || count === 0) return
    const rowIndex = Math.min(removing.rowIndex, count - 1)
    const node = api.getDisplayedRowAtIndex(rowIndex)
    const row = node?.id == null ? undefined : drawnRows(container).get(node.id)
    const control = row?.querySelector<HTMLElement>(removing.control)
    const column =
      control?.closest("[col-id]")?.getAttribute("col-id") ??
      api.getAllDisplayedColumns()[0]
    if (column == null) return
    api.ensureIndexVisible(rowIndex)
    api.setFocusedCell(rowIndex, column)
    control?.focus()
  }, [containerRef, apiRef])
}
