import { useMemo, type RefObject } from "react"

import type { DataGridColumn } from "./data-grid"
import { useWidth } from "./use-width"

export function useVisibleColumns<T>(
  containerRef: RefObject<HTMLElement | null>,
  allColumns: readonly DataGridColumn<T>[],
  mayHide: boolean
): readonly DataGridColumn<T>[] {
  const hides = allColumns.some((column) => column.hideBelow !== undefined)
  const width = useWidth(containerRef, hides && mayHide)
  return useMemo(
    () =>
      width === 0
        ? allColumns
        : allColumns.filter(
            (column) =>
              column.hideBelow === undefined || width >= column.hideBelow
          ),
    [allColumns, width]
  )
}
