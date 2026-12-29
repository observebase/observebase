import { useCallback, type ReactElement } from "react"
import {
  ArrowDownIcon,
  ArrowUpIcon,
  BracesIcon,
  ClockIcon,
  HashIcon,
  ToggleLeftIcon,
  TypeIcon,
} from "lucide-react"

import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from "@/components/ui/tooltip"
import { cn } from "@/lib/utils"

import type { FieldResolver } from "../field-config"
import { ColumnFilterMenu } from "./column-filter-menu"
import { typeWord, type Sort } from "./table-layout"
import {
  cellOf,
  type FooterRow,
  type TableRow as ModelRow,
} from "./table-model"

import { alignClasses, justifyClasses, type ColumnView } from "./column-view"
const typeIcons = {
  number: HashIcon,
  string: TypeIcon,
  time: ClockIcon,
  bool: ToggleLeftIcon,
  other: BracesIcon,
}

function HeaderTooltip({
  text,
  children,
}: {
  text: string | undefined
  children: ReactElement
}) {
  if (text === undefined) return children
  return (
    <Tooltip>
      <TooltipTrigger render={children} />
      <TooltipContent side="top" role="tooltip">
        {text}
      </TooltipContent>
    </Tooltip>
  )
}

function SortLabel({
  view: { column, hideHeader },
  showTypeIcons,
  direction,
}: {
  view: ColumnView
  showTypeIcons: boolean
  direction: Sort["direction"] | undefined
}) {
  const TypeMark = typeIcons[column.type]
  return (
    <>
      {showTypeIcons ? (
        <TypeMark
          className="size-3 shrink-0 text-muted-foreground"
          aria-hidden="true"
        />
      ) : null}
      <span className={hideHeader ? "sr-only" : undefined}>{column.label}</span>
      {showTypeIcons ? (
        <span className="sr-only">, {typeWord(column.type)}</span>
      ) : null}
      {direction === "ascending" ? (
        <ArrowUpIcon className="size-3 shrink-0" aria-hidden="true" />
      ) : null}
      {direction === "descending" ? (
        <ArrowDownIcon className="size-3 shrink-0" aria-hidden="true" />
      ) : null}
    </>
  )
}

export function HeaderContent({
  view,
  sort,
  showHeader,
  showTypeIcons,
  rows,
  fields,
  kept,
  onSort,
  onToggle,
  onClear,
}: {
  view: ColumnView
  sort: Sort | null
  showHeader: boolean
  showTypeIcons: boolean
  rows: ModelRow[]
  fields: FieldResolver
  kept: ReadonlySet<string>
  onSort: (key: string) => void
  onToggle: (key: string, value: string) => void
  onClear: (key: string) => void
}) {
  const { column } = view
  const textOf = useCallback(
    (row: ModelRow) => cellOf(fields, column, row).text,
    [fields, column]
  )
  return (
    <span
      className={cn(
        "flex w-full min-w-0 items-center gap-1 px-2",
        view.align === "right"
          ? "flex-row-reverse justify-start"
          : justifyClasses[view.align],
        alignClasses[view.align],
        view.wrapHeader && "py-1"
      )}
    >
      {showHeader ? (
        <HeaderTooltip text={view.description}>
          <button
            type="button"
            onClick={() => onSort(column.key)}
            className={cn(
              "inline-flex min-w-0 items-center gap-1 rounded-sm font-medium outline-none hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring",
              view.align === "right" && "flex-row-reverse",
              view.wrapHeader
                ? "text-left break-words whitespace-normal"
                : "truncate"
            )}
          >
            <SortLabel
              view={view}
              showTypeIcons={showTypeIcons}
              direction={sort?.key === column.key ? sort.direction : undefined}
            />
          </button>
        </HeaderTooltip>
      ) : (
        column.label
      )}
      {showHeader && view.filterable ? (
        <ColumnFilterMenu
          label={column.label}
          rows={rows}
          textOf={textOf}
          kept={kept}
          onToggle={(value) => onToggle(column.key, value)}
          onClear={() => onClear(column.key)}
        />
      ) : null}
    </span>
  )
}

export function FooterCell({
  footer,
  index,
  view,
}: {
  footer: FooterRow
  index: number
  view: ColumnView
}) {
  const className = cn(
    "flex h-full w-full items-center px-2",
    justifyClasses[view.align],
    view.column.type === "number" && "tabular-nums"
  )
  if (index > 0) {
    return <span className={className}>{footer.cells[index]}</span>
  }
  return (
    <span
      className={cn(className, "justify-between gap-2 font-medium")}
      data-footer-label={footer.label}
    >
      <span>{footer.label}</span>
      {footer.cells[0] !== null ? (
        <span className="tabular-nums">{footer.cells[0]}</span>
      ) : null}
    </span>
  )
}
