import {
  ClientSideRowModelApiModule,
  ColumnApiModule,
  ClientSideRowModelModule,
  RowApiModule,
  RowAutoHeightModule,
  RowStyleModule,
  ScrollApiModule,
  type GridApi,
  type GridReadyEvent,
  type GetRowIdParams,
  type ProcessRowParams,
} from "ag-grid-community"
import { AgGridReact } from "ag-grid-react"
import {
  useCallback,
  useLayoutEffect,
  useMemo,
  useImperativeHandle,
  useRef,
  type ReactElement,
  type ReactNode,
  type Ref,
} from "react"

import { useNarrow } from "@/lib/use-narrow"
import { cn } from "@/lib/utils"

import { focusEntryCell, handleCellKey, leaveGridOnTab } from "./cell-keys"
import { useColumnDefs } from "./column-defs"
import { DetailRenderContext } from "./detail-row"
import { FullWidthRow, useFullWidthRows } from "./full-width-rows"
import { gridLayout, pagerHeight } from "./layout"
import { gridLines, type GridLine } from "./lines"
import {
  NarrowRowsContext,
  type FullWidthRows,
  type NarrowRows,
} from "./narrow-row"
import { gridTheme } from "./theme"
import { useContentSizedRows } from "./use-content-sized-rows"
import { useFillHeight } from "./use-fill-height"
import { useFocusAfterRemoving } from "./use-focus-after-removing"
import { useGridName } from "./use-grid-name"
import { useKeepScroll } from "./use-keep-scroll"
import { useOverflowCue } from "./use-overflow-cue"
import { useRevealRow } from "./use-reveal-row"
import { useRowHighlight } from "./use-row-highlight"
import { useRowKeys } from "./use-row-keys"
import { useVisibleColumns } from "./use-visible-columns"

const modules = [
  ClientSideRowModelModule,
  ColumnApiModule,
  RowAutoHeightModule,
  RowStyleModule,
  ClientSideRowModelApiModule,
  RowApiModule,
  ScrollApiModule,
]

export type DataGridColumn<T> = {
  id: string
  header: string
  cell: (row: T) => ReactNode
  align?: "left" | "right"
  width?: number
  minWidth?: number | undefined
  flex?: number
  sortable?: boolean
  autoHeight?: boolean
  action?: boolean
  status?: boolean
  headerCell?: () => ReactNode
  hideBelow?: number
}

export type DataGridSort = {
  key: string
  direction: "ascending" | "descending"
}

export type DataGridRemoval = {
  rowId: string
  control: string
}

type DataGridDetail<T> = {
  open: ReadonlySet<string>
  render: (row: T) => ReactNode
}

function rowSizes(compact: boolean, narrow: boolean) {
  const headerHeight = compact ? 32 : 36
  return {
    rowHeight: compact ? 32 : 40,
    headerHeight: narrow ? 0 : headerHeight,
  }
}

const controlFocusClass =
  "[&_.ag-cell-focus:has(:focus-visible)]:border-transparent! [&_.ag-cell-focus:has(:focus-visible)]:shadow-none! [&_.ag-cell-focus:has(:focus-visible)]:outline-none!"
const pinnedCueClass =
  "data-overflowing:[&_.ag-styled-root]:[--ag-pinned-column-border:1px_solid_var(--border)]!"

export function DataGrid<T>({
  label,
  labelledBy,
  rows,
  columns: allColumns,
  rowId,
  sort = null,
  onSort,
  highlightedRowId = null,
  onHighlightRow,
  selectedRowIds,
  revealRowId = null,
  keepScrollOnPrepend = false,
  detail,
  compact = false,
  rowAttributes,
  bare = false,
  empty,
  fullWidthRow,
  busy = false,
  focusAfterRemoving = null,
  rowKeysColumn,
  pager,
  ref,
  className,
}: {
  label?: string
  labelledBy?: string
  rows: readonly T[]
  columns: readonly DataGridColumn<T>[]
  rowId: (row: T) => string
  sort?: DataGridSort | null
  onSort?: (key: string) => void
  highlightedRowId?: string | null
  onHighlightRow?: (rowId: string | null) => void
  selectedRowIds?: ReadonlySet<string>
  revealRowId?: string | null
  keepScrollOnPrepend?: boolean
  detail?: DataGridDetail<T>
  compact?: boolean
  rowAttributes?: (row: T) => Readonly<Record<string, string>>
  bare?: boolean
  empty?: ReactNode
  fullWidthRow?: FullWidthRows<T>
  busy?: boolean
  focusAfterRemoving?: DataGridRemoval | null
  rowKeysColumn?: string
  pager?: ReactElement
  ref?: Ref<HTMLDivElement | null>
  className?: string
}) {
  const narrow = useNarrow()
  const containerRef = useRef<HTMLDivElement>(null)
  const showsEmpty = rows.length === 0 && empty !== undefined
  const columns = useVisibleColumns(
    containerRef,
    allColumns,
    !narrow && !showsEmpty
  )
  const rowAttributesRef = useRef(rowAttributes)
  useImperativeHandle<HTMLDivElement | null, HTMLDivElement | null>(
    ref,
    () => containerRef.current
  )
  useLayoutEffect(() => {
    rowAttributesRef.current = rowAttributes
  })
  const open = detail?.open
  const hasDetail = detail !== undefined
  const lines = useMemo(() => gridLines(rows, rowId, open), [rows, rowId, open])
  const getRowId = useCallback(
    ({ data }: GetRowIdParams<GridLine<T>>) => data.id,
    []
  )
  const { rowClassRules, highlight, onCellMouseOver } = useRowHighlight<T>(
    highlightedRowId,
    selectedRowIds,
    onHighlightRow
  )
  const processRowPostCreate = useCallback(
    ({ eRow, node }: ProcessRowParams<GridLine<T>>) => {
      const attributes =
        node.data === undefined || node.data.detail
          ? undefined
          : rowAttributesRef.current?.(node.data.row)
      for (const [name, value] of Object.entries(attributes ?? {})) {
        eRow.setAttribute(name, value)
      }
    },
    []
  )
  const narrowRows = useMemo(
    () =>
      // eslint-disable-next-line @typescript-eslint/consistent-type-assertions -- a React context cannot carry the grid's row type parameter; NarrowRow reads it back for this grid's rows only
      ({
        columns,
        onHighlight: highlight,
        fullWidth: fullWidthRow,
      }) as NarrowRows<unknown>,
    [columns, highlight, fullWidthRow]
  )
  const fullWidthRows = useFullWidthRows(narrow, hasDetail, fullWidthRow)
  // eslint-disable-next-line @typescript-eslint/consistent-type-assertions -- a React context cannot carry the grid's row type parameter; DetailRow calls it with this grid's rows only
  const renderDetail = detail?.render as
    ((row: unknown) => ReactNode) | undefined
  const layout = gridLayout(rows.length)
  const height = useFillHeight(
    containerRef,
    layout === "normal",
    pager === undefined ? 0 : pagerHeight
  )

  const columnDefs = useColumnDefs(columns, narrow, sort, onSort)

  const apiRef = useRef<GridApi<GridLine<T>> | null>(null)
  useRowKeys(containerRef, apiRef, rowKeysColumn)
  const layoutRef = useRef(layout)
  useLayoutEffect(() => {
    layoutRef.current = layout
  })
  const { remeasure, measured } = useContentSizedRows(
    containerRef,
    apiRef,
    allColumns,
    !narrow && !hasDetail && fullWidthRow === undefined && !showsEmpty,
    rows.length > 0
  )
  const updateOverflowCue = useOverflowCue(containerRef)

  const reveal = useRevealRow(containerRef, apiRef, layoutRef, revealRowId)
  const { anchorFirstRow, restoreAnchor } = useKeepScroll(
    containerRef,
    apiRef,
    layoutRef,
    keepScrollOnPrepend
  )
  const focusNeighbourOfRemoved = useFocusAfterRemoving(
    containerRef,
    apiRef,
    focusAfterRemoving
  )
  const onRowDataUpdated = useCallback(() => {
    restoreAnchor()
    focusNeighbourOfRemoved()
    remeasure()
    updateOverflowCue()
  }, [restoreAnchor, focusNeighbourOfRemoved, remeasure, updateOverflowCue])
  const onFirstDataRendered = useCallback(() => {
    reveal()
    remeasure()
    updateOverflowCue()
  }, [reveal, remeasure, updateOverflowCue])

  const labelGrid = useGridName(containerRef, label, labelledBy)
  const onGridReady = useCallback(
    (event: GridReadyEvent<GridLine<T>>) => {
      apiRef.current = event.api
      labelGrid()
    },
    [labelGrid]
  )

  if (showsEmpty) return <>{empty}</>

  const grid = (
    <div
      ref={containerRef}
      data-layout={narrow ? "narrow" : "wide"}
      data-dom-layout={layout}
      tabIndex={-1}
      aria-busy={busy || undefined}
      className={cn(
        "w-full text-13 outline-none [&_.ag-cell-auto-height]:flex! [&_.ag-cell-auto-height]:items-center! [&_.ag-cell-auto-height>.ag-cell-wrapper]:w-full [&_.row-selected]:bg-selection!",
        controlFocusClass,
        pinnedCueClass,
        !measured && "invisible",
        bare &&
          "[&_.ag-root-wrapper]:rounded-none! [&_.ag-root-wrapper]:border-0! [&_.ag-styled-root]:[--ag-background-color:transparent]! [&_.ag-styled-root]:[--ag-chrome-background-color:transparent]! [&_.ag-styled-root]:[--ag-header-background-color:transparent]!",
        className
      )}
      style={layout === "normal" ? { height } : undefined}
      onPointerOver={(event) => {
        if (
          event.target instanceof Element &&
          event.target.closest(".ag-header") !== null
        )
          highlight(null)
      }}
      onPointerLeave={() => onHighlightRow?.(null)}
      onKeyDownCapture={(event) =>
        handleCellKey(event.nativeEvent, event.currentTarget)
      }
    >
      <DetailRenderContext value={renderDetail}>
        <NarrowRowsContext value={narrowRows}>
          <AgGridReact<GridLine<T>>
            key={narrow ? "narrow" : "wide"}
            modules={modules}
            theme={gridTheme}
            domLayout={layout}
            rowData={lines}
            columnDefs={columnDefs}
            getRowId={getRowId}
            {...rowSizes(compact, narrow)}
            suppressMovableColumns
            ensureDomOrder
            tabToNextCell={leaveGridOnTab}
            focusGridInnerElement={focusEntryCell}
            fullWidthCellRenderer={FullWidthRow}
            {...fullWidthRows}
            rowClassRules={rowClassRules}
            processRowPostCreate={processRowPostCreate}
            onCellMouseOver={onCellMouseOver}
            onGridReady={onGridReady}
            onFirstDataRendered={onFirstDataRendered}
            onGridSizeChanged={updateOverflowCue}
            onColumnResized={updateOverflowCue}
            onDisplayedColumnsChanged={updateOverflowCue}
            onBodyScroll={anchorFirstRow}
            onRowDataUpdated={onRowDataUpdated}
          />
        </NarrowRowsContext>
      </DetailRenderContext>
    </div>
  )

  if (pager === undefined) return grid
  return (
    <div className="flex w-full flex-col">
      {grid}
      <div className="pt-2">{pager}</div>
    </div>
  )
}
