import { useCallback, useId, useMemo, useState } from "react"
import { ChevronDownIcon, ChevronRightIcon } from "lucide-react"

import {
  PanelGrid,
  type PanelGridColumn,
} from "@/components/data-grid/panel-grid"
import { cn } from "@/lib/utils"

import type { FieldResolver } from "../field-config"
import { nestedGridHeight, nestedRowPx } from "./table-layout"
import {
  cellOf,
  tableModel,
  type NestedRows,
  type TableRow as ModelRow,
  type TableModel,
} from "./table-model"
import type { ColumnView } from "./column-view"

export const maxRows = 1000

export const rowKey = (row: ModelRow) => row.key

function NestedTable({
  nested,
  fields,
  zone,
  label,
}: {
  nested: NestedRows
  fields: FieldResolver
  zone: string | undefined
  label: string
}) {
  const model = useMemo(
    () => tableModel([nested.frame], fields, zone),
    [nested.frame, fields, zone]
  )
  const rows = useMemo(() => model.rows.slice(0, maxRows), [model.rows])
  const columns = useMemo(
    () =>
      model.columns.map((column): PanelGridColumn<ModelRow> => ({
        id: column.key,
        label: column.label,
        header: () => (
          <span
            className={cn(
              "w-full truncate px-2 font-medium",
              column.type === "number" ? "text-right" : "text-left"
            )}
          >
            {column.label}
          </span>
        ),
        cell: (row) => (
          <span
            className={cn(
              "flex h-full w-full items-center truncate px-2",
              column.type === "number" && "justify-end tabular-nums"
            )}
          >
            {cellOf(fields, column, row).text}
          </span>
        ),
      })),
    [model.columns, fields]
  )
  const capped = nestedGridHeight(rows.length, nested.headers)
  const grid = (
    <PanelGrid
      label={label}
      rows={rows}
      columns={columns}
      rowId={rowKey}
      rowHeight={nestedRowPx}
      headerHeight={nested.headers ? nestedRowPx : 0}
      height={capped === null ? "rows" : "fill"}
    />
  )
  return capped === null ? grid : <div style={{ height: capped }}>{grid}</div>
}

export function ExpandButton({
  row,
  label,
  expanded,
  detailId,
  onToggle,
}: {
  row: ModelRow
  label: string
  expanded: boolean
  detailId: string
  onToggle: (key: string) => void
}) {
  const Chevron = expanded ? ChevronDownIcon : ChevronRightIcon
  return (
    <span className="flex h-full items-center px-1">
      <button
        type="button"
        aria-expanded={expanded}
        aria-controls={detailId}
        aria-label={`${expanded ? "Collapse" : "Expand"} ${label}`}
        onClick={() => onToggle(row.key)}
        className="inline-flex size-6 items-center justify-center rounded-sm outline-none hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring"
      >
        <Chevron className="size-4" aria-hidden="true" />
      </button>
    </span>
  )
}

export function useNestedRows(
  model: TableModel,
  views: readonly ColumnView[],
  fields: FieldResolver,
  zone: string | undefined
) {
  const [open, setOpen] = useState<ReadonlySet<string>>(new Set())
  const baseId = useId()
  const expandable = useMemo(
    () => model.rows.some((row) => row.nested !== null),
    [model.rows]
  )
  const toggleOpen = useCallback((key: string) => {
    setOpen((current) => {
      const next = new Set(current)
      if (!next.delete(key)) next.add(key)
      return next
    })
  }, [])

  const details = useMemo(
    () => ({
      open,
      render: (row: ModelRow) => {
        if (row.nested === null) return null
        const label = views[0]
          ? cellOf(fields, views[0].column, row).text
          : "row"
        return (
          <div id={`${baseId}-${row.key}`} className="pl-[18px]">
            <NestedTable
              nested={row.nested}
              fields={fields}
              zone={zone}
              label={`${label} rows`}
            />
          </div>
        )
      },
    }),
    [open, views, fields, baseId, zone]
  )

  return { open, toggleOpen, details, expandable, baseId }
}

export type NestedRowsState = ReturnType<typeof useNestedRows>
