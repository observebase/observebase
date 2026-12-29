import { useCallback, useMemo, useState } from "react"

import type { FieldResolver } from "../field-config"
import { compareNumbers } from "../transforms/names"
import { filterRows, type ColumnFilters } from "./column-filter"
import {
  initialSort,
  pageRows,
  pageSizeFor,
  rowHeightOf,
  type Sort,
} from "./table-layout"
import { cellOf, footerRows, type TableModel } from "./table-model"
import { wireText } from "../display-read"

import { maxRows } from "./nested-rows"
const collator = new Intl.Collator("en", { numeric: true })

function lastRank(value: unknown): number {
  if (value === null || value === undefined) return 2
  return Number.isNaN(value) ? 1 : 0
}

function compareValues(a: unknown, b: unknown): number {
  const rank = lastRank(a) - lastRank(b)
  if (rank !== 0 || lastRank(a) !== 0) return rank
  if (typeof a === "number" && typeof b === "number") {
    return compareNumbers(a, b)
  }
  return collator.compare(wireText(a), wireText(b))
}

export function useTableRows(
  model: TableModel,
  fields: FieldResolver,
  display: Record<string, unknown>,
  height: number
) {
  const showHeader = display.header !== false
  const rowHeight = rowHeightOf(display)
  const paginate = display.pagination === true
  const [pick, setPick] = useState<{ from: string; sort: Sort | null } | null>(
    null
  )
  const [filters, setFilters] = useState<ColumnFilters>(new Map())
  const [requestedPage, setPage] = useState(0)
  const initial = useMemo(
    () => initialSort(model.columns, display),
    [model.columns, display]
  )
  const initialId = initial ? `${initial.key}:${initial.direction}` : ""
  const sort = showHeader && pick?.from === initialId ? pick.sort : initial

  const filtered = useMemo(() => {
    const byKey = new Map(model.columns.map((column) => [column.key, column]))
    return filterRows(model.rows, filters, (key, row) => {
      const column = byKey.get(key)
      return column ? cellOf(fields, column, row).text : ""
    })
  }, [model.rows, model.columns, filters, fields])

  const sorted = useMemo(() => {
    if (!sort) return filtered
    const factor = sort.direction === "ascending" ? 1 : -1
    return [...filtered].sort((a, b) => {
      const av = a.values[sort.key]
      const bv = b.values[sort.key]
      if (lastRank(av) !== 0 || lastRank(bv) !== 0) {
        return compareValues(av, bv)
      }
      return compareValues(av, bv) * factor
    })
  }, [filtered, sort])

  const footer = useMemo(
    () => footerRows(model.columns, filtered, display),
    [model.columns, filtered, display]
  )

  const footerCount = footer.length
  const pageSize = useMemo(
    () =>
      pageSizeFor(height, rowHeight, {
        header: showHeader,
        footerRows: footerCount,
      }),
    [height, rowHeight, showHeader, footerCount]
  )
  const page = useMemo(
    () => pageRows(sorted, requestedPage, pageSize),
    [sorted, requestedPage, pageSize]
  )
  const rows = useMemo(
    () => (paginate ? page.rows : sorted.slice(0, maxRows)),
    [paginate, page, sorted]
  )

  const toggleSort = useCallback(
    (key: string) => {
      let next: Sort | null = null
      if (sort?.key !== key) next = { key, direction: "ascending" }
      else if (sort.direction === "ascending") {
        next = { key, direction: "descending" }
      }
      setPick({ from: initialId, sort: next })
      setPage(0)
    },
    [sort, initialId]
  )

  const changeFilters = useCallback((next: ColumnFilters) => {
    setFilters(next)
    setPage(0)
  }, [])

  return {
    rows,
    sorted,
    footer,
    sort,
    toggleSort,
    filters,
    changeFilters,
    page: paginate ? page : null,
    pageSize,
    setPage,
  }
}

export type TableRows = ReturnType<typeof useTableRows>
