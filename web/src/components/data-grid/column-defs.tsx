import type {
  ColDef,
  ICellRendererParams,
  IHeaderParams,
} from "ag-grid-community"
import { ChevronDownIcon, ChevronUpIcon } from "lucide-react"
import {
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  type ReactNode,
} from "react"

import { cn } from "@/lib/utils"

import { keepKeysOnFocusedControl } from "./cell-keys"
import type { DataGridColumn, DataGridSort } from "./data-grid"
import { columnSizing } from "./layout"
import type { GridLine } from "./lines"
import { TruncatedText } from "./truncated-text"

type CellParams<T> = ICellRendererParams<GridLine<T>> & {
  column: DataGridColumn<T>
}

function GridCell<T>({ data, column }: CellParams<T>) {
  if (data === undefined) return null
  const content = column.cell(data.row)
  const plainText =
    column.autoHeight !== true &&
    (typeof content === "string" || typeof content === "number")
  return (
    <div
      className={cn(
        "flex min-w-0 items-center leading-normal",
        column.autoHeight === true ? "whitespace-normal" : "h-full",
        column.align === "right" && "justify-end text-right"
      )}
    >
      {plainText ? <TruncatedText>{content}</TruncatedText> : content}
    </div>
  )
}

type HeaderParams = IHeaderParams & {
  headerCell?: () => ReactNode
  align: "left" | "right"
  direction: DataGridSort["direction"] | null
  onSort?: () => void
  hidden: boolean
}

function SortHeader({
  displayName,
  headerCell,
  eGridHeader,
  align,
  direction,
  onSort,
  hidden,
}: HeaderParams) {
  const sortRef = useRef(onSort)
  useLayoutEffect(() => {
    sortRef.current = onSort
    if (onSort === undefined) eGridHeader.removeAttribute("aria-sort")
    else eGridHeader.setAttribute("aria-sort", direction ?? "none")
  })
  useEffect(() => {
    function onKeyDown(event: KeyboardEvent) {
      if (event.target !== eGridHeader) return
      if (event.key !== "Enter" && event.key !== " ") return
      if (sortRef.current === undefined) return
      event.preventDefault()
      sortRef.current()
    }
    eGridHeader.addEventListener("keydown", onKeyDown)
    return () => eGridHeader.removeEventListener("keydown", onKeyDown)
  }, [eGridHeader])

  if (onSort === undefined) {
    return (
      <span
        className={cn(
          "flex w-full min-w-0 items-center",
          align === "right" && "justify-end text-right",
          hidden && "sr-only"
        )}
      >
        {headerCell === undefined ? (
          <TruncatedText>{displayName}</TruncatedText>
        ) : (
          headerCell()
        )}
      </span>
    )
  }
  const Arrow = direction === "ascending" ? ChevronUpIcon : ChevronDownIcon
  return (
    <button
      type="button"
      tabIndex={-1}
      onClick={onSort}
      className={cn(
        "flex h-full w-full min-w-0 items-center gap-1 text-left hover:text-foreground",
        align === "right" && "flex-row-reverse text-right",
        direction !== null && "text-foreground"
      )}
    >
      {headerCell?.() ?? <TruncatedText>{displayName}</TruncatedText>}
      {direction !== null ? (
        <Arrow className="size-3 shrink-0" aria-hidden="true" />
      ) : null}
    </button>
  )
}

export function useColumnDefs<T>(
  columns: readonly DataGridColumn<T>[],
  narrow: boolean,
  sort: DataGridSort | null,
  onSort: ((key: string) => void) | undefined
): ColDef<GridLine<T>>[] {
  const sortRef = useRef(onSort)
  useLayoutEffect(() => {
    sortRef.current = onSort
  })
  const sorts = onSort !== undefined
  const sortKey = sort?.key ?? null
  const sortDirection = sort?.direction ?? null
  return useMemo<ColDef<GridLine<T>>[]>(
    () =>
      columns.map((column) => ({
        colId: column.id,
        headerName: column.header,
        sortable: false,
        suppressKeyboardEvent: keepKeysOnFocusedControl,
        cellRenderer: GridCell,
        cellRendererParams: { column },
        headerComponent: SortHeader,
        headerComponentParams: {
          headerCell: column.headerCell,
          align: column.align ?? "left",
          hidden: column.action === true,
          direction: sortKey === column.id ? sortDirection : null,
          onSort:
            column.sortable && sorts
              ? () => sortRef.current?.(column.id)
              : undefined,
        },
        ...(narrow
          ? { flex: 1, minWidth: 1 }
          : {
              ...columnSizing(column),
              ...(column.autoHeight === undefined
                ? {}
                : { autoHeight: column.autoHeight }),
            }),
      })),
    [columns, narrow, sorts, sortKey, sortDirection]
  )
}
