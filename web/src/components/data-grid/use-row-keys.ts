import { useEffect, type RefObject } from "react"
import type { GridApi } from "ag-grid-community"

import { isEditableTarget } from "@/lib/shortcuts"
import { pageHasFocus, rowStep } from "@/shortcuts/row-keys"

function rowIndexAt(container: Element, target: EventTarget | null) {
  if (!(target instanceof Element) || !container.contains(target)) return null
  const index = target.closest("[role=row][row-id]")?.getAttribute("row-index")
  return index == null ? null : Number(index)
}

export function useRowKeys<T>(
  containerRef: RefObject<HTMLElement | null>,
  apiRef: RefObject<GridApi<T> | null>,
  columnId: string | undefined
) {
  useEffect(() => {
    if (columnId === undefined) return
    function onKeyDown(event: KeyboardEvent) {
      const step = rowStep(event)
      const container = containerRef.current
      const api = apiRef.current
      if (step === 0 || event.defaultPrevented) return
      if (container === null || api === null || api.isDestroyed()) return
      if (isEditableTarget(event.target)) return
      const from = rowIndexAt(container, event.target)
      if (from === null && (step === -1 || !pageHasFocus(event.target))) return
      const index = from === null ? 0 : from + step
      const columns = api.getAllDisplayedColumns()
      const column =
        columns.find((shown) => shown.getColId() === columnId) ?? columns[0]
      if (column === undefined || index < 0) return
      if (index >= api.getDisplayedRowCount()) return
      event.preventDefault()
      api.ensureIndexVisible(index)
      api.setFocusedCell(index, column)
      container
        .querySelector(`[role=row][row-index="${index}"]`)
        ?.scrollIntoView({ block: "nearest" })
    }
    window.addEventListener("keydown", onKeyDown)
    return () => window.removeEventListener("keydown", onKeyDown)
  }, [containerRef, apiRef, columnId])
}
