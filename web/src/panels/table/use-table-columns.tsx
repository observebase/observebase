import { useMemo } from "react"

import type { PanelGridColumn } from "@/components/data-grid/panel-grid"

import type { StableActionRunner } from "../actions/action-runner"
import type { FieldResolver, LinkScope } from "../field-config"
import { clearFilter, toggleValue } from "./column-filter"
import { columnWidths, frozenCount, rowSizing } from "./table-layout"
import {
  cellOf,
  cellSpecAt,
  type TableColumn,
  type TableRow as ModelRow,
  type TableModel,
} from "./table-model"
import { ExpandButton, type NestedRowsState } from "./nested-rows"
import type { TableRows } from "./use-table-rows"
import { BodyCell } from "./body-cell"
import { FooterCell, HeaderContent } from "./header-and-footer"

import { cellFill, type ColumnView } from "./column-view"
const expandWidth = 32
const expandColumnId = "expand"

const noKept: ReadonlySet<string> = new Set()

function oneRowPerSource(rows: readonly ModelRow[]): ModelRow[] {
  const seen = new Set<unknown>()
  return rows.filter((row) => {
    if (seen.has(row.source.frame)) return false
    seen.add(row.source.frame)
    return true
  })
}

function growsWith(
  fields: FieldResolver,
  display: Record<string, unknown>,
  column: TableColumn,
  samples: readonly ModelRow[]
): boolean {
  return samples.some((row) => {
    const spec = cellSpecAt(fields, column, row)
    return (
      rowSizing(display, spec.dynamicHeight).grows ||
      spec.wrap ||
      spec.type === "json"
    )
  })
}

export function useTableColumns(
  { sort, toggleSort, filters, changeFilters, footer }: TableRows,
  { open, toggleOpen, expandable, baseId }: NestedRowsState,
  {
    model,
    views,
    fields,
    display,
    links,
    runner,
    width,
  }: {
    model: TableModel
    views: readonly ColumnView[]
    fields: FieldResolver
    display: Record<string, unknown>
    links: LinkScope
    runner: StableActionRunner
    width: number
  }
) {
  const showHeader = display.header !== false
  const showTypeIcons = display.typeIcons === true
  const frozen = frozenCount(display)
  const layout = useMemo(
    () =>
      columnWidths(
        model.columns.map(({ config }) => ({
          width: config.width,
          minWidth: config.minWidth,
        })),
        width,
        frozen > 0
      ),
    [model.columns, width, frozen]
  )

  const samples = useMemo(() => oneRowPerSource(model.rows), [model.rows])
  const columns = useMemo(() => {
    const firstView = views[0]
    const labelOf = (row: ModelRow) =>
      firstView ? cellOf(fields, firstView.column, row).text : "row"
    const expand: PanelGridColumn<ModelRow>[] = expandable
      ? [
          {
            id: expandColumnId,
            label: "Details",
            header: () => <span className="sr-only">Details</span>,
            width: expandWidth,
            pinned: frozen > 0,
            cell: (row) =>
              row.nested ? (
                <ExpandButton
                  row={row}
                  label={labelOf(row)}
                  expanded={open.has(row.key)}
                  detailId={`${baseId}-${row.key}`}
                  onToggle={toggleOpen}
                />
              ) : null,
          },
        ]
      : []
    return [
      ...expand,
      ...views.map((view, index): PanelGridColumn<ModelRow> => {
        const key = view.column.key
        const autoHeight = growsWith(fields, display, view.column, samples)
        const columnWidth = layout?.widths[index]
        return {
          id: key,
          label: view.column.label,
          header: () => (
            <HeaderContent
              view={view}
              sort={sort}
              showHeader={showHeader}
              showTypeIcons={showTypeIcons}
              rows={model.rows}
              fields={fields}
              kept={filters.get(key) ?? noKept}
              onSort={toggleSort}
              onToggle={(column, value) =>
                changeFilters(toggleValue(filters, column, value))
              }
              onClear={(column) => changeFilters(clearFilter(filters, column))}
            />
          ),
          ...(showHeader
            ? {
                sort: sort?.key === key ? sort.direction : "none",
                onSort: () => toggleSort(key),
              }
            : {}),
          cell: (row) => (
            <BodyCell
              view={view}
              views={views}
              row={row}
              fields={fields}
              scope={links}
              display={display}
              autoHeight={autoHeight}
              runner={runner}
            />
          ),
          cellStyle: (row) => ({
            backgroundColor: cellFill(fields, views, view.column, row) ?? "",
          }),
          footer: (row) => {
            const line = footer[row]
            return line === undefined ? null : (
              <FooterCell footer={line} index={index} view={view} />
            )
          },
          ...(columnWidth === undefined ? {} : { width: columnWidth }),
          pinned: index < frozen,
          autoHeight,
          wrapHeader: showHeader && view.wrapHeader,
        }
      }),
    ]
  }, [
    views,
    expandable,
    frozen,
    open,
    baseId,
    toggleOpen,
    fields,
    display,
    samples,
    sort,
    showHeader,
    showTypeIcons,
    model.rows,
    filters,
    toggleSort,
    changeFilters,
    links,
    runner,
    footer,
    layout,
  ])

  return { columns, fitsContent: layout === null }
}
