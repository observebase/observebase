import type { FieldResolver } from "../field-config"
import { alignOf, type Align } from "./table-layout"
import {
  cellOf,
  cellSpecAt,
  rowFill,
  type TableColumn,
  type TableRow as ModelRow,
} from "./table-model"

export const alignClasses: Record<Align, string> = {
  left: "text-left",
  center: "text-center",
  right: "text-right",
}

export const justifyClasses: Record<Align, string> = {
  left: "justify-start",
  center: "justify-center",
  right: "justify-end",
}

export type ColumnView = {
  column: TableColumn
  align: Align
  inspect: boolean
  filterable: boolean
  hideHeader: boolean
  wrapHeader: boolean
  description: string | undefined
}

export function cellFill(
  fields: FieldResolver,
  views: readonly ColumnView[],
  column: TableColumn,
  row: ModelRow
): string | null {
  const whole = rowFill(
    fields,
    views.map((view) => view.column),
    row
  )
  if (whole !== null) return whole
  const spec = cellSpecAt(fields, column, row)
  return spec.type === "background" ? cellOf(fields, column, row).color : null
}

export function columnViews(columns: readonly TableColumn[]): ColumnView[] {
  return columns.map((column) => ({
    column,
    align: alignOf(column.config.align, column.type),
    inspect: column.config.inspect,
    filterable: column.config.filterable,
    hideHeader: column.config.hideHeader,
    wrapHeader: column.config.wrapHeader,
    description: column.config.fieldDescription,
  }))
}
