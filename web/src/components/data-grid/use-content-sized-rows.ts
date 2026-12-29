import type { GridApi } from "ag-grid-community"
import type { RefObject } from "react"

import type { DataGridColumn } from "./data-grid"
import { useRemeasureRows } from "./use-remeasure-rows"
import { useRowsMeasured } from "./use-rows-measured"

export function useContentSizedRows<T, L>(
  containerRef: RefObject<HTMLElement | null>,
  apiRef: RefObject<GridApi<L> | null>,
  columns: readonly DataGridColumn<T>[],
  mayGrow: boolean,
  hasRows: boolean
) {
  const active = mayGrow && columns.some((column) => column.autoHeight === true)
  const remeasure = useRemeasureRows(containerRef, apiRef, active)
  const measured = useRowsMeasured(containerRef, active && hasRows)
  return { remeasure, measured }
}
