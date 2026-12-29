import { useMemo, useRef } from "react"
import { ChevronLeftIcon, ChevronRightIcon } from "lucide-react"

import {
  PanelGrid,
  type PanelGridHandle,
} from "@/components/data-grid/panel-grid"
import { Button } from "@/components/ui/button"

import { useStableActionRunner } from "../actions/action-runner"
import type { PanelRenderer } from "../types"
import { footerRowPx, headerPx, rowHeightOf, rowHeightPx } from "./table-layout"
import { selectFrames, tableModel } from "./table-model"
import { columnViews } from "./column-view"
import { maxRows, rowKey, useNestedRows } from "./nested-rows"
import { useTableRows } from "./use-table-rows"
import { useTableColumns } from "./use-table-columns"
import { useTableAnchors } from "./use-table-anchors"

function Pagination({
  page,
  pageCount,
  onPage,
}: {
  page: number
  pageCount: number
  onPage: (page: number) => void
}) {
  return (
    <div className="flex h-10 shrink-0 items-center justify-end gap-2 border-t border-border px-2">
      <p role="status" className="text-muted-foreground tabular-nums">
        Page {page + 1} of {pageCount}
      </p>
      <Button
        size="icon-xs"
        aria-label="Previous page"
        disabled={page === 0}
        onClick={() => onPage(page - 1)}
      >
        <ChevronLeftIcon aria-hidden="true" />
      </Button>
      <Button
        size="icon-xs"
        aria-label="Next page"
        disabled={page >= pageCount - 1}
        onClick={() => onPage(page + 1)}
      >
        <ChevronRightIcon aria-hidden="true" />
      </Button>
    </div>
  )
}

const TablePanel: PanelRenderer = ({
  panel,
  frames,
  fields,
  display,
  zone,
  meta,
  links,
  width,
  height,
}) => {
  const shownFrames = useMemo(
    () => selectFrames(frames, display.frameIndex),
    [frames, display.frameIndex]
  )
  const model = useMemo(
    () => tableModel(shownFrames, fields, zone),
    [shownFrames, fields, zone]
  )
  const gridRef = useRef<PanelGridHandle>(null)
  const regionRef = useRef<HTMLDivElement>(null)
  const { runner, dialog } = useStableActionRunner(panel.id, meta)
  const views = useMemo(() => columnViews(model.columns), [model.columns])
  const showHeader = display.header !== false
  const table = useTableRows(model, fields, display, height)
  const { rows, sorted, footer, page, setPage } = table
  const nested = useNestedRows(model, views, fields, zone)
  const { columns, fitsContent } = useTableColumns(table, nested, {
    model,
    views,
    fields,
    display,
    links,
    runner,
    width,
  })
  const measure = useTableAnchors(regionRef, gridRef, table, {
    views,
    fields,
    showHeader,
    width,
    height,
  })

  return (
    <div className="flex flex-col text-xs" style={{ width, height }}>
      <div
        ref={regionRef}
        role="region"
        aria-label={`${panel.title} table`}
        className="min-h-0 flex-1"
      >
        <PanelGrid
          ref={gridRef}
          label={panel.title}
          rows={rows}
          columns={columns}
          rowId={rowKey}
          rowHeight={rowHeightPx(rowHeightOf(display))}
          headerHeight={showHeader ? headerPx : 0}
          footerRows={footer.length}
          footerHeight={footerRowPx}
          {...(nested.expandable ? { details: nested.details } : {})}
          sizeToContent={fitsContent}
          onLayout={measure}
        />
      </div>
      {!page && sorted.length > maxRows ? (
        <p className="shrink-0 px-2 py-1.5 text-muted-foreground">
          Showing {maxRows.toLocaleString("en")} of{" "}
          {sorted.length.toLocaleString("en")} rows
        </p>
      ) : null}
      {page ? <Pagination {...page} onPage={setPage} /> : null}
      {dialog}
    </div>
  )
}

export default TablePanel
