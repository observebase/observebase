import type { Cell } from "./stack"

export type TooltipSort = "none" | "asc" | "desc"

export type TooltipRow = { index: number; value: number }

export type StackEntry = {
  stacked: boolean
  below: number | null
  value: number
}

export type TooltipRowOptions = {
  sort: TooltipSort
  hideZeros: boolean
  cumulative: boolean
  stack: readonly StackEntry[]
}

export function candidateRows(
  entries: readonly {
    hideInTooltip: boolean
    values: readonly Cell[]
    nonFinite?: readonly Cell[] | undefined
  }[],
  idx: number,
  isShown: (index: number) => boolean
): TooltipRow[] {
  return entries.flatMap((entry, index) => {
    const value = entry.values[idx] ?? entry.nonFinite?.[idx]
    return !entry.hideInTooltip && isShown(index) && typeof value === "number"
      ? [{ index, value }]
      : []
  })
}

function ascending(a: TooltipRow, b: TooltipRow): number {
  const aNaN = Number.isNaN(a.value)
  const bNaN = Number.isNaN(b.value)
  if (aNaN || bNaN) return aNaN === bNaN ? 0 : aNaN ? -1 : 1
  return a.value === b.value ? 0 : a.value < b.value ? -1 : 1
}

export type TooltipRows = { rows: TooltipRow[]; total: number }

function stackedTotals(stack: readonly StackEntry[]): number[] {
  const totals: number[] = []
  stack.forEach((entry, index) => {
    const lower = entry.below === null ? 0 : (totals[entry.below] ?? Number.NaN)
    totals[index] = entry.stacked ? entry.value + lower : entry.value
  })
  return totals
}

export function tooltipRows(
  rows: readonly TooltipRow[],
  { sort, hideZeros, cumulative, stack }: TooltipRowOptions,
  limit: number
): TooltipRows {
  const totals = cumulative ? stackedTotals(stack) : []
  const shown = rows
    .filter((row) => !hideZeros || row.value !== 0)
    .map((row) => {
      const total = totals[row.index]
      return cumulative &&
        stack[row.index]?.stacked &&
        total !== undefined &&
        Number.isFinite(row.value)
        ? { index: row.index, value: total }
        : row
    })
  if (sort === "asc") shown.sort(ascending)
  if (sort === "desc") shown.sort((a, b) => ascending(b, a))
  return { rows: shown.slice(0, limit), total: shown.length }
}
