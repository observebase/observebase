import { useMemo, useState } from "react"

import { foldedRows } from "./fold"
import { filterSpans } from "./span-filters"
import { rowHeight } from "./trace-rows"
import { windowRows } from "./trace-model"
import type { TraceViewProps } from "./traces-panel"
import type { TraceState } from "./use-trace-state"

const windowAfter = 200
const overscan = 10

export function useTraceRows(
  { model, filters, height, attributes }: TraceViewProps,
  { groups, collapsed, shown, openId }: TraceState
) {
  const [scrollTop, setScrollTop] = useState(0)
  const [detailHeight, setDetailHeight] = useState(0)
  const filtered = useMemo(
    () => filterSpans(model.spans, filters),
    [model.spans, filters]
  )
  const rows = useMemo(
    () => foldedRows(filtered.spans, groups, collapsed, shown),
    [filtered.spans, groups, collapsed, shown]
  )
  const openIndex = rows.findIndex(
    (row) => row.kind === "span" && row.span.id === openId
  )
  const inline = attributes === "inline"
  const windowed = rows.length > windowAfter
  const range = windowed
    ? windowRows({
        count: rows.length,
        rowHeight,
        scrollTop,
        viewport: height,
        openIndex: inline ? openIndex : -1,
        detailHeight: inline ? detailHeight : 0,
        overscan,
      })
    : { start: 0, end: rows.length, before: 0, after: 0 }
  const detailRendered = openIndex >= range.start && openIndex < range.end
  return {
    filtered,
    rows,
    range,
    windowed,
    inline,
    openIndex,
    detailRendered,
    detailHeight,
    setDetailHeight,
    setScrollTop,
  }
}

export type TraceRows = ReturnType<typeof useTraceRows>
