import { useCallback, useEffect, useId, useMemo, useRef, useState } from "react"
import { Link } from "@tanstack/react-router"

import { useNarrow } from "@/lib/use-narrow"
import { CopyButton } from "@/components/copy-button"
import { EmptyState } from "@/components/empty-state"
import { Alert, AlertDescription } from "@/components/ui/alert"
import { Button, buttonVariants } from "@/components/ui/button"
import { useDisabledReason } from "@/components/ui/disabled-reason"
import { Label } from "@/components/ui/label"
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select"
import type { WireFrame } from "@/dashboards/queries"
import type { DatasourceStatus } from "@/datasources/queries"
import { traceLink } from "@/lib/links"
import { cn } from "@/lib/utils"
import {
  logsDisplay,
  type LogEntry,
  type LogLevelKind,
} from "@/panels/logs/logs-model"
import {
  LogsView,
  type ColumnSort,
  type LogSelection,
  type LogsViewModel,
  type NewSince,
} from "@/panels/logs/logs-panel"
import type { DataPanel } from "@/spec"

import { anchorNs, serviceNameOf } from "./context-query"
import { ColumnsHeader, FieldsMenu } from "./fields-menu"
import { defaultColumns, fieldNames, lineId } from "./line-fields"
import { usePrepared } from "./prepared"
import { sortsRangeOldestFirst } from "./search"
import { volumeKindNames, volumeKinds } from "./volume"
import { spanIdOf, traceIdOf, traceRangeAround } from "./trace-link"
import { useFirstRowShortcut } from "./row-shortcut"
import { useElementSize } from "@/lib/use-element-size"

type ExploreLogsProps = {
  frames: WireFrame[]
  datasourceUid: string
  title: string
  height: number
  display: Record<string, unknown>
  detailActions?: ((selection: LogSelection) => React.ReactNode) | undefined
  isMarked?: ((entry: LogEntry) => boolean) | undefined
  isNew?: ((entry: LogEntry) => boolean) | undefined
  newSince?: NewSince | undefined
  selectedKey?: string | null | undefined
  onSelectedChange?: ((selection: LogSelection | null) => void) | undefined
  detailsId?: string | undefined
  columns?: readonly string[] | undefined
  columnSort?: ColumnSort | null | undefined
  hiddenLevels?: ReadonlySet<LogLevelKind> | undefined
  onModel?: ((model: LogsViewModel) => void) | undefined
}

export function ExploreLogs({
  frames,
  datasourceUid,
  title,
  height,
  display,
  detailActions,
  isMarked,
  isNew,
  newSince,
  selectedKey,
  onSelectedChange,
  detailsId,
  columns,
  columnSort,
  hiddenLevels,
  onModel,
}: ExploreLogsProps) {
  const panel = useMemo<DataPanel>(
    () => ({
      id: "logs",
      type: "logs",
      title: "Logs",
      datasource: datasourceUid,
      gridPos: { x: 0, y: 0, w: 24, h: 10 },
      queries: [{ query: "" }],
      display,
    }),
    [datasourceUid, display]
  )
  const prepared = usePrepared(panel, frames)
  const logs = useMemo(() => logsDisplay(prepared.display), [prepared.display])
  const { ref, width } = useElementSize<HTMLDivElement>()
  return (
    <div ref={ref} className="min-w-0" style={{ height }}>
      {width > 0 ? (
        <LogsView
          panelTitle={title}
          frames={prepared.frames}
          fields={prepared.fields}
          zone={undefined}
          display={logs}
          width={width}
          height={height}
          {...(detailActions === undefined ? {} : { detailActions })}
          {...(isMarked === undefined ? {} : { isMarked })}
          {...(isNew === undefined ? {} : { isNew })}
          {...(newSince === undefined ? {} : { newSince })}
          {...(selectedKey === undefined ? {} : { selectedKey })}
          {...(onSelectedChange === undefined ? {} : { onSelectedChange })}
          {...(detailsId === undefined ? {} : { detailsId })}
          {...(columns === undefined ? {} : { columns })}
          {...(columnSort === undefined ? {} : { columnSort })}
          {...(hiddenLevels === undefined ? {} : { hiddenLevels })}
          {...(onModel === undefined ? {} : { onModel })}
        />
      ) : null}
    </div>
  )
}

const resultsDisplay = {
  showTime: true,
  showLabels: false,
  details: true,
  detailsMode: "inline",
  controls: false,
}

export type ResultsView = {
  order: "newest" | "oldest"
  wrap: boolean
  prettify: boolean
  columnSort: ColumnSort | null
}

export function openingView(phone: boolean): ResultsView {
  return { order: "newest", wrap: phone, prettify: false, columnSort: null }
}

type ResultsModel = LogsViewModel & { frames: WireFrame[] }

const columnSortValue = "column"
const orderLockedReason = "Live tail keeps the oldest lines first"

function sortOptions(sort: ColumnSort | null, type: string) {
  return [
    { value: "newest", label: "Newest first" },
    {
      value: "oldest",
      label: sortsRangeOldestFirst(type)
        ? "Oldest first"
        : "Oldest first on this page",
    },
    ...(sort === null
      ? []
      : [
          {
            value: columnSortValue,
            label: `${sort.name} ${sort.direction === "asc" ? "A to Z" : "Z to A"}`,
          },
        ]),
  ]
}

function TogglePill({
  pressed,
  label,
  onToggle,
  children,
}: {
  pressed: boolean
  label?: string
  onToggle: () => void
  children: React.ReactNode
}) {
  return (
    <Button
      type="button"
      variant="outline"
      size="xs"
      aria-pressed={pressed}
      aria-label={label}
      className="aria-pressed:bg-selection narrow:h-11"
      onClick={onToggle}
    >
      {children}
    </Button>
  )
}

function contextBlocker(
  datasource: DatasourceStatus,
  entry: LogEntry
): string | undefined {
  if (anchorNs(entry) === null) return "This line has no time."
  if (datasource.type === "clickhouse" && serviceNameOf(entry) === null) {
    return "This line has no ServiceName."
  }
  return undefined
}

export function OpenTraceLink({
  traceId,
  traceDatasource,
  time,
  spanId,
  className,
  children,
}: {
  traceId: string
  traceDatasource: string
  time: number
  spanId: string | undefined
  className?: string
  children: React.ReactNode
}) {
  return (
    <Link
      {...traceLink(traceId, traceDatasource, traceRangeAround(time), spanId)}
      aria-label={`Open trace ${traceId}`}
      className={className}
    >
      {children}
    </Link>
  )
}

function shownLevelNames(hidden: ReadonlySet<LogLevelKind>): string[] {
  return volumeKinds
    .filter((kind) => !hidden.has(kind))
    .map((kind) => volumeKindNames[kind])
}

export function levelFilterText(hidden: ReadonlySet<LogLevelKind>): string {
  return `Showing only ${shownLevelNames(hidden).join(", ")} lines on this page`
}

function levelPhrase(hidden: ReadonlySet<LogLevelKind>): string {
  const names = shownLevelNames(hidden)
  return names.length < 2
    ? names.join("")
    : `${names.slice(0, -1).join(", ")} or ${names.at(-1) ?? ""}`
}

export function levelEmptyTitle(hidden: ReadonlySet<LogLevelKind>): string {
  return `No ${levelPhrase(hidden)} lines on this page`
}

export function newestLevelsLabel(hidden: ReadonlySet<LogLevelKind>): string {
  return `Show the newest ${levelPhrase(hidden)} lines`
}

export function LogsResults({
  frames,
  datasource,
  traceDatasource,
  height,
  selectedKey,
  onSelect,
  onContext,
  detailsId,
  view,
  onViewChange,
  columns,
  onColumnsChange,
  linkedId,
  onLinkedChange,
  hiddenLevels,
  onShowAllLevels,
  onNewestLevels,
  listTitle = "Query results",
  orderLocked = false,
  onRendered,
  isMarked,
  isNew,
  newSince,
}: {
  frames: WireFrame[]
  datasource: DatasourceStatus
  traceDatasource: string | null
  height: number
  selectedKey: string | null
  onSelect: (selection: LogSelection | null) => void
  onContext: (selection: LogSelection) => void
  detailsId: string
  view: ResultsView
  onViewChange: (change: Partial<ResultsView>) => void
  columns: readonly string[]
  onColumnsChange: (names: string[]) => void
  linkedId: string | undefined
  onLinkedChange: (id: string | undefined) => void
  hiddenLevels?: ReadonlySet<LogLevelKind> | undefined
  onShowAllLevels?: (() => void) | undefined
  onNewestLevels?: (() => void) | undefined
  listTitle?: string | undefined
  orderLocked?: boolean | undefined
  onRendered?: (() => void) | undefined
  isMarked?: ((entry: LogEntry) => boolean) | undefined
  isNew?: ((entry: LogEntry) => boolean) | undefined
  newSince?: NewSince | undefined
}) {
  const phone = useNarrow()
  useFirstRowShortcut()
  const sortId = useId()
  const { ref: rowsRef, height: rowsHeight } = useElementSize<HTMLDivElement>()
  const [emitted, setEmitted] = useState<ResultsModel | null>(null)
  const model = emitted?.frames === frames ? emitted : null
  const handleModel = useCallback(
    (next: LogsViewModel) => {
      setEmitted({ frames, ...next })
      onRendered?.()
    },
    [frames, onRendered]
  )
  const names = useMemo(
    () => (model === null ? [] : fieldNames(model.entries)),
    [model]
  )
  const shownColumns = useMemo(
    () =>
      columns.length > 0 ? columns : defaultColumns(datasource.type, names),
    [columns, datasource.type, names]
  )
  const levelColumn = useMemo(
    () => model?.entries.some((entry) => entry.level !== null) ?? false,
    [model]
  )

  const linked = useMemo(
    () =>
      model === null || linkedId === undefined
        ? undefined
        : model.entries.find((entry) => lineId(entry) === linkedId),
    [model, linkedId]
  )
  const selectedId = useMemo(() => {
    const entry =
      selectedKey === null
        ? undefined
        : model?.entries.find((candidate) => candidate.key === selectedKey)
    return entry === undefined ? null : lineId(entry)
  }, [model, selectedKey])
  const linkedMissing =
    !phone && model !== null && linkedId !== undefined && linked === undefined
  const opened = useRef<string | undefined>(undefined)
  const hadSelection = useRef(false)

  useEffect(() => {
    if (linkedId === undefined) {
      opened.current = undefined
      return
    }
    if (phone || model === null || linked === undefined) return
    if (opened.current === linkedId) return
    opened.current = linkedId
    const selection = model.selectionFor(linked.key)
    if (selection !== null) onSelect(selection)
  }, [linkedId, phone, model, linked, onSelect])

  useEffect(() => {
    if (phone) return
    if (selectedKey === null) {
      if (!hadSelection.current) return
      hadSelection.current = false
      if (linkedId !== undefined) onLinkedChange(undefined)
      return
    }
    if (selectedId === null) return
    hadSelection.current = true
    if (selectedId !== linkedId) {
      opened.current = selectedId
      onLinkedChange(selectedId)
    }
  }, [phone, selectedKey, selectedId, linkedId, onLinkedChange])

  const display = useMemo(
    () => ({
      ...resultsDisplay,
      order: view.order,
      wrap: view.wrap,
      prettify: view.prettify,
    }),
    [view.order, view.wrap, view.prettify]
  )
  const detailActions = useCallback(
    (selection: LogSelection) => {
      const { entry } = selection
      const traceId = traceIdOf(entry)
      const noContext = contextBlocker(datasource, entry)
      return (
        <>
          <Button
            type="button"
            variant="outline"
            size="xs"
            className="narrow:h-11"
            disabled={noContext !== undefined}
            title={noContext}
            onClick={() => onContext(selection)}
          >
            Show context
          </Button>
          {traceId !== null &&
          traceDatasource !== null &&
          entry.time !== null ? (
            <OpenTraceLink
              traceId={traceId}
              traceDatasource={traceDatasource}
              time={entry.time}
              spanId={spanIdOf(entry)}
              className={cn(
                buttonVariants({ variant: "outline", size: "xs" }),
                "narrow:h-11"
              )}
            >
              Open trace
            </OpenTraceLink>
          ) : null}
          <CopyButton
            text={entry.message}
            label="Copy line"
            variant="outline"
            size="xs"
            className="narrow:h-11"
            icon={false}
          >
            Copy line
          </CopyButton>
        </>
      )
    },
    [datasource, onContext, traceDatasource]
  )
  const options = sortOptions(view.columnSort, datasource.type)
  const sortLocked = useDisabledReason(orderLocked ? orderLockedReason : null)
  return (
    <div className="flex flex-col" style={{ height }}>
      <div
        role="toolbar"
        aria-label="Results view"
        className="@container/toolbar flex h-8 shrink-0 items-center gap-3 px-4 text-13 narrow:h-11 narrow:border-b narrow:border-border"
      >
        <div className="flex items-center gap-2">
          <Label htmlFor={sortId} className="text-xs font-normal">
            Sort
          </Label>
          <Select
            disabled={orderLocked}
            items={options}
            value={view.columnSort === null ? view.order : columnSortValue}
            onValueChange={(next) => {
              if (next === "newest" || next === "oldest") {
                onViewChange({ order: next, columnSort: null })
              }
            }}
          >
            <SelectTrigger
              id={sortId}
              className="h-6 py-0 text-xs narrow:h-11"
              {...sortLocked.props}
            >
              <SelectValue placeholder="Sort order" />
            </SelectTrigger>
            <SelectContent alignItemWithTrigger={false} align="start">
              {options.map((option) => (
                <SelectItem key={option.value} value={option.value}>
                  {option.label}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
          <span className="sr-only">{sortLocked.hint}</span>
        </div>
        <TogglePill
          pressed={view.wrap}
          onToggle={() => onViewChange({ wrap: !view.wrap })}
        >
          Wrap
        </TogglePill>
        <TogglePill
          pressed={view.prettify}
          label="Pretty-print JSON"
          onToggle={() => onViewChange({ prettify: !view.prettify })}
        >
          JSON
        </TogglePill>
        {phone ? null : (
          <FieldsMenu
            names={names}
            chosen={shownColumns}
            onChange={onColumnsChange}
          />
        )}
        {hiddenLevels === undefined || hiddenLevels.size === 0 ? null : (
          <span className="text-xs whitespace-nowrap text-muted-foreground">
            {levelFilterText(hiddenLevels)}
          </span>
        )}
      </div>
      {linkedMissing ? (
        <div className="shrink-0 px-2 pb-2">
          <Alert>
            <AlertDescription className="flex items-center justify-between gap-2">
              The linked line is not in these results.
              <Button
                type="button"
                variant="outline"
                size="xs"
                onClick={() => onLinkedChange(undefined)}
              >
                Clear
              </Button>
            </AlertDescription>
          </Alert>
        </div>
      ) : null}
      {phone ? null : (
        <div className="shrink-0 bg-background">
          <ColumnsHeader
            columns={shownColumns}
            levelColumn={levelColumn}
            orderLockedReason={orderLocked ? orderLockedReason : undefined}
            order={view.order}
            sort={view.columnSort}
            onFlipOrder={() => {
              if (orderLocked) return
              onViewChange({
                order: view.order === "newest" ? "oldest" : "newest",
                columnSort: null,
              })
            }}
            onSort={(columnSort) => {
              if (!orderLocked) onViewChange({ columnSort })
            }}
            onColumnsChange={onColumnsChange}
          />
        </div>
      )}
      <div ref={rowsRef} className="relative min-h-0 flex-1">
        {hiddenLevels !== undefined &&
        hiddenLevels.size > 0 &&
        model?.entries.length === 0 ? (
          <div className="absolute inset-0 z-10 bg-background">
            <EmptyState
              title={levelEmptyTitle(hiddenLevels)}
              action={
                <div className="flex flex-wrap items-center justify-center gap-2">
                  {onNewestLevels === undefined ? null : (
                    <Button
                      type="button"
                      variant="outline"
                      size="sm"
                      onClick={onNewestLevels}
                    >
                      {newestLevelsLabel(hiddenLevels)}
                    </Button>
                  )}
                  {onShowAllLevels === undefined ? null : (
                    <Button
                      type="button"
                      variant="ghost"
                      size="sm"
                      onClick={onShowAllLevels}
                    >
                      Show every level
                    </Button>
                  )}
                </div>
              }
            >
              The level chips filter only the lines loaded here.
            </EmptyState>
          </div>
        ) : null}
        {rowsHeight > 0 ? (
          <ExploreLogs
            frames={frames}
            datasourceUid={datasource.uid}
            title={listTitle}
            height={rowsHeight}
            display={display}
            isMarked={isMarked}
            isNew={isNew}
            newSince={newSince}
            {...(phone ? { detailActions } : {})}
            selectedKey={selectedKey}
            onSelectedChange={phone ? undefined : onSelect}
            detailsId={detailsId}
            columns={phone ? undefined : shownColumns}
            columnSort={view.columnSort}
            hiddenLevels={hiddenLevels}
            onModel={handleModel}
          />
        ) : null}
      </div>
    </div>
  )
}
