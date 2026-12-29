import {
  memo,
  useCallback,
  useEffect,
  useId,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type ReactNode,
} from "react"

import { BreakableName } from "@/components/breakable-name"
import { Checkbox } from "@/components/ui/checkbox"
import { Label } from "@/components/ui/label"
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select"
import { cn } from "@/lib/utils"

import { rectWithin, surfaceOf, useAnchorPublisher } from "../anchor-layout"
import { clip, type Size } from "../anchors"
import type { FieldResolver } from "../field-config"
import { withUniqueKeys } from "../frames"
import { scrollWithin, visibleBand } from "../list-anchors"
import { thresholdIcons } from "../thresholds"
import type { PanelRenderer } from "../types"
import type { LogAnchorLayout } from "./anchors"
import { keptHeights, logWindow, rowOffsets } from "./log-window"
import {
  detailText,
  formatLogTime,
  logsModel,
  maxEntries,
  messageTokens,
  showsAttributes,
  withoutLevels,
  breaksLines,
  type DedupStrategy,
  type Labels,
  type LogDetail,
  type LogEntry,
  type LogLevelKind,
  logsDisplay,
  type LogsDisplay,
  type MessageToken,
  type TimePrecision,
} from "./logs-model"

const levelIcons = {
  error: thresholdIcons.critical,
  warning: thresholdIcons.warning,
  info: thresholdIcons.info,
} as const

const levelColors: Record<LogLevelKind, string> = {
  error: "text-status-critical",
  warning: "text-status-warning",
  info: "text-threshold-info",
  other: "",
}

const tokenClasses: Record<MessageToken["kind"], string> = {
  text: "",
  key: "text-syntax-keyword",
  string: "text-syntax-string",
  number: "text-syntax-number",
  level: "font-semibold",
}

const dedupOptions: { value: DedupStrategy; label: string }[] = [
  { value: "none", label: "No deduplication" },
  { value: "exact", label: "Exact" },
  { value: "numbers", label: "Ignore numbers" },
  { value: "signature", label: "Ignore letters and numbers" },
]

type ViewState = Pick<LogsDisplay, "order" | "wrap" | "showTime" | "dedup">

const orderOptions: { value: ViewState["order"]; label: string }[] = [
  { value: "newest", label: "Newest first" },
  { value: "oldest", label: "Oldest first" },
]

export type LogSelection = {
  entry: LogEntry
  streamLabels: Labels
  fields: FieldResolver
}

type DetailActions = (selection: LogSelection) => ReactNode

export type ColumnSort = { name: string; direction: "asc" | "desc" }

export type LogsViewModel = {
  entries: readonly LogEntry[]
  selectionFor: (key: string) => LogSelection | null
}

const timeColumnWidth = "176px"
const levelColumnWidth = "minmax(4.5rem,92px)"
const fieldColumnWidth = "minmax(3rem,100px)"
const messageColumnWidth = "minmax(min(14rem,40%),1fr)"

export function columnTemplate(layout: {
  showTime: boolean
  levelColumn: boolean
  count: number
}): string {
  return [
    layout.showTime ? timeColumnWidth : null,
    layout.levelColumn ? levelColumnWidth : null,
    ...Array.from({ length: layout.count }, () => fieldColumnWidth),
    messageColumnWidth,
  ]
    .filter((width) => width !== null)
    .join(" ")
}

export function columnValue(
  entry: LogEntry,
  name: string,
  fields: FieldResolver,
  zone: string | undefined
): string {
  const detail = entry.details.find((candidate) => candidate.name === name)
  return detail === undefined ? "" : detailText(fields, detail, zone)
}

const windowAfter = 200
const overscan = 10

type DetailsMode = "off" | "inline" | "sidebar" | "external"

function labelText(labels: Labels): string {
  return Object.entries(labels)
    .map(([name, value]) => `${name}=${value}`)
    .join(" ")
}

function Message({ text, highlight }: { text: string; highlight: boolean }) {
  const tokens = useMemo(
    () => (highlight ? messageTokens(text) : null),
    [text, highlight]
  )
  if (!tokens) return text
  return tokens.map((token, index) => (
    <span key={index} className={tokenClasses[token.kind]}>
      {token.text}
    </span>
  ))
}

export function LogDetails({
  details,
  fields,
  zone,
  id,
  actions,
  layout = "panel",
}: {
  details: readonly LogDetail[]
  fields: FieldResolver
  zone: string | undefined
  id?: string
  actions?: ReactNode
  layout?: "panel" | "drawer"
}) {
  return (
    <>
      {actions ? (
        <div
          role="group"
          aria-label="Line actions"
          className="flex flex-wrap gap-2 px-2 pt-1.5"
        >
          {actions}
        </div>
      ) : null}
      <dl
        id={id}
        className={cn(
          "grid gap-x-3 gap-y-0.5",
          layout === "drawer"
            ? "grid-cols-[minmax(0,8rem)_minmax(0,1fr)] text-xs"
            : "grid-cols-[minmax(5rem,max-content)_minmax(0,1fr)] px-2 pt-0.5 pb-2"
        )}
      >
        {withUniqueKeys(details, (detail) => detail.name).map(
          ({ key, item: detail }) => (
            <div key={key} className="contents">
              <dt
                className={cn(
                  "text-muted-foreground",
                  layout === "drawer" && "font-mono [overflow-wrap:anywhere]"
                )}
              >
                <BreakableName name={detail.name} />
              </dt>
              <dd className="font-mono [overflow-wrap:anywhere] whitespace-pre-wrap">
                {detailText(fields, detail, zone)}
              </dd>
            </div>
          )
        )}
      </dl>
    </>
  )
}

type RowProps = {
  entry: LogEntry
  fields: FieldResolver
  zone: string | undefined
  wrap: boolean
  showTime: boolean
  showLabels: boolean
  timePrecision: TimePrecision | undefined
  highlight: boolean
  levelColumn: boolean
  columns: readonly string[] | undefined
  detailsMode: DetailsMode
  selected: boolean
  controlsId: string
  onSelect: (key: string | null) => void
  marked: boolean
  arrived: boolean
  divider: string | undefined
  detailActions: DetailActions | undefined
  commonLabels: Labels
  setSize: number | undefined
  posInSet: number | undefined
  tabStop: boolean
}

const rowButtonClasses =
  "flex min-h-7 w-full items-start gap-2 px-2 py-1 text-left outline-none @max-xl:flex-wrap @max-xl:gap-y-0"

const gridRowClasses =
  "grid min-h-7 w-full items-start gap-x-2 px-2 py-1 text-left outline-none"

const LogRow = memo(function LogRow({
  entry,
  fields,
  zone,
  wrap,
  showTime,
  showLabels,
  timePrecision,
  highlight,
  levelColumn,
  columns,
  detailsMode,
  selected,
  controlsId,
  onSelect,
  marked,
  arrived,
  divider,
  detailActions,
  commonLabels,
  setSize,
  posInSet,
  tabStop,
}: RowProps) {
  const [open, setOpen] = useState(false)
  const detailsId = useId()
  const kind = entry.level?.kind ?? "other"
  const Icon = kind === "other" ? null : levelIcons[kind]
  const controlled = detailsMode === "sidebar" || detailsMode === "external"
  const expanded = controlled ? selected : open
  const wraps = wrap || breaksLines(entry.message)
  const timeCell = showTime ? (
    <span className="shrink-0 font-mono leading-5 text-muted-foreground tabular-nums">
      {entry.time === null ? (
        "-"
      ) : (
        <time dateTime={new Date(entry.time).toISOString()}>
          {formatLogTime(entry.time, timePrecision, zone)}
        </time>
      )}
    </span>
  ) : null
  const labelsCell =
    showLabels && Object.keys(entry.labels).length > 0 ? (
      <span
        data-logs-labels=""
        className="max-w-[40%] shrink-0 truncate font-mono leading-5 text-muted-foreground"
      >
        {labelText(entry.labels)}
      </span>
    ) : null
  const levelCell = levelColumn ? (
    <span
      data-logs-level=""
      title={entry.level?.word}
      className={cn(
        "flex shrink-0 items-center gap-1 leading-5",
        columns === undefined ? "w-[4.5rem]" : "min-w-0",
        kind === "other" ? "text-muted-foreground" : "text-foreground"
      )}
    >
      {Icon ? (
        <Icon
          className={cn("size-3 shrink-0", levelColors[kind])}
          aria-hidden="true"
        />
      ) : null}
      <span className="truncate">{entry.level?.word}</span>
    </span>
  ) : null
  const messageCells = (
    <>
      <span
        data-logs-message=""
        className={cn(
          "min-w-0 flex-1 font-mono leading-5 text-foreground",
          wraps ? "[overflow-wrap:anywhere] whitespace-pre-wrap" : "truncate"
        )}
      >
        <Message text={entry.message} highlight={highlight} />
      </span>
      {marked ? <span className="sr-only">Selected line</span> : null}
      {arrived ? <span className="sr-only">, new</span> : null}
      {entry.repeats > 1 ? (
        <span
          data-logs-repeats=""
          className="shrink-0 leading-5 text-muted-foreground tabular-nums"
        >
          Repeated {entry.repeats} times
        </span>
      ) : null}
    </>
  )
  const line =
    columns === undefined ? (
      <>
        {timeCell}
        {labelsCell}
        {levelCell}
        <span className="flex min-w-0 flex-1 items-start gap-2 @max-xl:basis-full">
          {messageCells}
        </span>
      </>
    ) : (
      <>
        {timeCell}
        {levelCell}
        {columns.map((name) => {
          const value = columnValue(entry, name, fields, zone)
          return (
            <span
              key={name}
              data-logs-column={name}
              title={value}
              className="truncate font-mono leading-5 text-muted-foreground"
            >
              {value}
            </span>
          )
        })}
        <span className="flex min-w-0 items-start gap-2">
          {labelsCell}
          {messageCells}
        </span>
      </>
    )
  const rowClasses = columns === undefined ? rowButtonClasses : gridRowClasses
  const rowStyle =
    columns === undefined
      ? undefined
      : {
          gridTemplateColumns: columnTemplate({
            showTime,
            levelColumn,
            count: columns.length,
          }),
        }
  return (
    <li
      data-level={kind}
      data-key={entry.key}
      data-marked={marked ? "" : undefined}
      data-new={arrived ? "" : undefined}
      aria-setsize={setSize}
      aria-posinset={posInSet}
      className={cn(
        "relative isolate border-b border-border before:pointer-events-none before:absolute before:inset-0 before:-z-10 before:bg-selection",
        setSize === undefined &&
          "[contain-intrinsic-size:auto_28px] [content-visibility:auto]",
        marked || arrived
          ? "before:opacity-100"
          : "before:opacity-0 before:transition-opacity before:duration-(--duration-panel) before:ease-out"
      )}
    >
      {divider === undefined ? null : (
        <div
          role="separator"
          aria-label={divider}
          className="flex items-center gap-2 px-2 py-1 text-muted-foreground"
        >
          <span aria-hidden="true" className="h-px flex-1 bg-ring" />
          <span aria-hidden="true">{divider}</span>
        </div>
      )}
      {detailsMode === "off" ? (
        <div className={rowClasses} style={rowStyle}>
          {line}
        </div>
      ) : (
        <button
          type="button"
          tabIndex={tabStop ? 0 : -1}
          aria-expanded={expanded}
          aria-controls={
            expanded ? (controlled ? controlsId : detailsId) : undefined
          }
          onClick={() =>
            controlled
              ? onSelect(selected ? null : entry.key)
              : setOpen((current) => !current)
          }
          style={rowStyle}
          className={cn(
            rowClasses,
            "hover:bg-selection focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset aria-expanded:bg-selection"
          )}
        >
          {line}
        </button>
      )}
      {detailsMode === "inline" && open ? (
        <LogDetails
          details={entry.details}
          fields={fields}
          zone={zone}
          id={detailsId}
          actions={detailActions?.({
            entry,
            streamLabels: { ...commonLabels, ...entry.labels },
            fields,
          })}
        />
      ) : null}
    </li>
  )
})

function ControlsBar({
  view,
  onChange,
}: {
  view: ViewState
  onChange: (change: Partial<ViewState>) => void
}) {
  const orderId = useId()
  const dedupId = useId()
  return (
    <div
      role="toolbar"
      aria-label="Log controls"
      className="flex shrink-0 flex-wrap items-center gap-x-4 gap-y-1 border-b border-border px-2 py-1.5"
    >
      <div className="flex items-center gap-2">
        <Label htmlFor={orderId} className="text-13 font-normal">
          Order
        </Label>
        <Select
          items={orderOptions}
          value={view.order}
          onValueChange={(order) => {
            if (order !== null) onChange({ order })
          }}
        >
          <SelectTrigger id={orderId}>
            <SelectValue />
          </SelectTrigger>
          <SelectContent alignItemWithTrigger={false} align="start">
            {orderOptions.map((option) => (
              <SelectItem key={option.value} value={option.value}>
                {option.label}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
      </div>
      <Label className="gap-2 text-13 font-normal">
        <Checkbox
          checked={view.wrap}
          onCheckedChange={(wrap) => onChange({ wrap })}
        />
        Wrap lines
      </Label>
      <Label className="gap-2 text-13 font-normal">
        <Checkbox
          checked={view.showTime}
          onCheckedChange={(showTime) => onChange({ showTime })}
        />
        Show time
      </Label>
      <div className="flex items-center gap-2">
        <Label htmlFor={dedupId} className="text-13 font-normal">
          Deduplication
        </Label>
        <Select
          items={dedupOptions}
          value={view.dedup}
          onValueChange={(dedup) => {
            if (dedup !== null) onChange({ dedup })
          }}
        >
          <SelectTrigger id={dedupId}>
            <SelectValue />
          </SelectTrigger>
          <SelectContent alignItemWithTrigger={false} align="start">
            {dedupOptions.map((option) => (
              <SelectItem key={option.value} value={option.value}>
                {option.label}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
      </div>
    </div>
  )
}

export type NewSince = {
  isFirst: (entry: LogEntry) => boolean
  label: string
}

export type LogsViewProps = {
  panelTitle: string
  frames: Parameters<typeof logsModel>[0]
  fields: FieldResolver
  zone: string | undefined
  display: LogsDisplay
  width: number
  height: number
  detailActions?: DetailActions
  isMarked?: (entry: LogEntry) => boolean
  isNew?: (entry: LogEntry) => boolean
  newSince?: NewSince
  selectedKey?: string | null
  onSelectedChange?: (selection: LogSelection | null) => void
  detailsId?: string
  columns?: readonly string[]
  columnSort?: ColumnSort | null
  hiddenLevels?: ReadonlySet<LogLevelKind>
  onModel?: (model: LogsViewModel) => void
}

const collator = new Intl.Collator(undefined, { numeric: true })

function sortedByColumn(
  entries: readonly LogEntry[],
  sort: ColumnSort,
  fields: FieldResolver,
  zone: string | undefined
): LogEntry[] {
  const sign = sort.direction === "asc" ? 1 : -1
  return entries
    .map((entry) => ({
      entry,
      value: columnValue(entry, sort.name, fields, zone),
    }))
    .sort((a, b) => sign * collator.compare(a.value, b.value))
    .map(({ entry }) => entry)
}

function rowButton(row: Element | null): HTMLButtonElement | null {
  return (
    Array.from(row?.children ?? []).find(
      (child): child is HTMLButtonElement => child instanceof HTMLButtonElement
    ) ?? null
  )
}

function siblingRowButton(
  target: EventTarget,
  step: 1 | -1
): HTMLElement | null | undefined {
  if (!(target instanceof HTMLButtonElement)) return undefined
  const row = target.parentElement
  if (row?.tagName !== "LI" || rowButton(row) !== target) return undefined
  const next = step === 1 ? row.nextElementSibling : row.previousElementSibling
  return rowButton(next)
}

function useRowHeights(enabled: boolean, live: ReadonlySet<string>) {
  const [heights, setHeights] = useState<ReadonlyMap<string, number>>(
    () => new Map()
  )
  const observerRef = useRef<ResizeObserver | null>(null)
  const observed = useRef(new Set<Element>())
  const liveRef = useRef(live)
  useEffect(() => {
    liveRef.current = live
  }, [live])
  useEffect(() => {
    if (!enabled) return
    const pending = new Map<string, number>()
    let frame = 0
    const observer = new ResizeObserver((records) => {
      for (const record of records) {
        const key = record.target.getAttribute("data-key") ?? undefined
        const height = firstBlockSize(record.borderBoxSize)
        if (key !== undefined && height !== undefined) pending.set(key, height)
      }
      if (frame !== 0 || pending.size === 0) return
      frame = requestAnimationFrame(() => {
        frame = 0
        const batch = new Map(pending)
        pending.clear()
        setHeights((current) => keptHeights(current, batch, liveRef.current))
      })
    })
    const elements = observed.current
    observerRef.current = observer
    return () => {
      cancelAnimationFrame(frame)
      observer.disconnect()
      elements.clear()
      observerRef.current = null
    }
  }, [enabled])
  const observebaseRows = useCallback((list: HTMLUListElement | null) => {
    const observer = observerRef.current
    if (!observer || !list) return
    for (const element of observed.current) {
      if (!element.isConnected) {
        observer.unobserve(element)
        observed.current.delete(element)
      }
    }
    for (const element of list.children) {
      if (!observed.current.has(element)) {
        observer.observe(element)
        observed.current.add(element)
      }
    }
  }, [])
  return { heights, observebaseRows }
}

function markedBand(
  scroller: HTMLElement,
  list: HTMLElement | null
): { top: number | undefined; bottom: number | undefined } {
  const row = list?.querySelector<HTMLElement>("[data-marked]")
  if (!row) return { top: undefined, bottom: undefined }
  const top =
    row.getBoundingClientRect().top -
    scroller.getBoundingClientRect().top +
    scroller.scrollTop
  return { top, bottom: top + row.getBoundingClientRect().height }
}

function useViewportHeight(element: HTMLDivElement | null) {
  const [height, setHeight] = useState(0)
  useEffect(() => {
    if (!element) return
    const observer = new ResizeObserver(([record]) => {
      if (record) setHeight(record.contentRect.height)
    })
    observer.observe(element)
    return () => observer.disconnect()
  }, [element])
  return height
}

type LogIndex = {
  byKey: ReadonlyMap<string, LogEntry>
  resolve: (id: string) => string | undefined
}

function logIndex(entries: readonly LogEntry[]): LogIndex {
  const byKey = new Map<string, LogEntry>()
  const byId = new Map<string, string>()
  for (const entry of entries) {
    byKey.set(entry.key, entry)
    const id = clip(entry.key)
    if (!byId.has(id)) byId.set(id, entry.key)
  }
  return { byKey, resolve: (id) => byId.get(id) }
}

function logAnchorLayout(
  scroller: HTMLElement,
  list: HTMLElement,
  { byKey, resolve }: LogIndex,
  body: Size,
  reveal: (key: string) => void
): LogAnchorLayout {
  const root = surfaceOf(scroller)
  const view = rectWithin(scroller, root)
  const lines: LogAnchorLayout["lines"][number][] = []
  for (const element of list.children) {
    const entry = byKey.get(element.getAttribute("data-key") ?? "")
    const rect = visibleBand(rectWithin(element, root), view)
    if (entry === undefined || rect === null) continue
    lines.push({ rect, entry })
  }
  return { body, lines, resolve, reveal }
}

export function LogsView({
  panelTitle,
  frames,
  fields,
  zone,
  display,
  width,
  height,
  detailActions,
  isMarked,
  isNew,
  newSince,
  selectedKey: controlledKey = null,
  onSelectedChange,
  detailsId,
  columns,
  columnSort = null,
  hiddenLevels,
  onModel,
}: LogsViewProps) {
  const [view, setView] = useState<ViewState>({
    order: display.order,
    wrap: display.wrap,
    showTime: display.showTime,
    dedup: display.dedup,
  })
  const [synced, setSynced] = useState({
    order: display.order,
    wrap: display.wrap,
  })
  if (synced.order !== display.order || synced.wrap !== display.wrap) {
    setSynced({ order: display.order, wrap: display.wrap })
    setView((current) => ({
      ...current,
      order: display.order,
      wrap: display.wrap,
    }))
  }
  const [internalKey, setInternalKey] = useState<string | null>(null)
  const sidebarId = useId()
  const change = useCallback(
    (next: Partial<ViewState>) =>
      setView((current) => ({ ...current, ...next })),
    []
  )
  const {
    entries: modelEntries,
    commonLabels,
    truncated,
  } = useMemo(
    () =>
      logsModel(
        frames,
        fields,
        {
          order: view.order,
          dedup: view.dedup,
          prettify: display.prettify,
          lineFields: display.lineFields,
        },
        zone
      ),
    [
      frames,
      fields,
      zone,
      view.order,
      view.dedup,
      display.prettify,
      display.lineFields,
    ]
  )
  const entries = useMemo(() => {
    const visible = withoutLevels(modelEntries, hiddenLevels)
    return columnSort === null
      ? visible
      : sortedByColumn(visible, columnSort, fields, zone)
  }, [modelEntries, hiddenLevels, columnSort, fields, zone])
  const levelColumn = useMemo(
    () => entries.some((entry) => entry.level !== null),
    [entries]
  )
  const detailsMode: DetailsMode = !display.details
    ? "off"
    : onSelectedChange
      ? "external"
      : display.detailsMode === "sidebar"
        ? "sidebar"
        : "inline"
  const selected = entries.find(
    (entry) =>
      entry.key === (detailsMode === "external" ? controlledKey : internalKey)
  )
  const selectionFor = useCallback(
    (key: string): LogSelection | null => {
      const entry = entries.find((candidate) => candidate.key === key)
      return entry
        ? {
            entry,
            streamLabels: { ...commonLabels, ...entry.labels },
            fields,
          }
        : null
    },
    [entries, commonLabels, fields]
  )
  const select = useCallback(
    (key: string | null) => {
      if (!onSelectedChange) {
        setInternalKey(key)
        return
      }
      onSelectedChange(key === null ? null : selectionFor(key))
    },
    [onSelectedChange, selectionFor]
  )
  useEffect(() => {
    onModel?.({ entries, selectionFor })
  }, [onModel, entries, selectionFor])
  const commonText = labelText(commonLabels)
  const windowed = entries.length > windowAfter
  const [scrollElement, setScrollElement] = useState<HTMLDivElement | null>(
    null
  )
  const [scrollTop, setScrollTop] = useState(0)
  const viewport = useViewportHeight(scrollElement)
  const keys = useMemo(() => entries.map((entry) => entry.key), [entries])
  const liveKeys = useMemo(() => new Set(keys), [keys])
  const { heights, observebaseRows } = useRowHeights(windowed, liveKeys)
  const listRef = useRef<HTMLUListElement>(null)
  const offsets = useMemo(
    () => (windowed ? rowOffsets(keys, heights) : []),
    [windowed, keys, heights]
  )
  const range = windowed
    ? logWindow({ offsets, scrollTop, viewport, overscan })
    : { start: 0, end: entries.length, before: 0, after: 0 }
  const rendered = entries.slice(range.start, range.end)
  const [focusedKey, setFocusedKey] = useState<string | null>(null)
  const tabKey =
    [focusedKey, selected?.key].find((key) =>
      rendered.some((entry) => entry.key === key)
    ) ?? rendered[0]?.key
  const firstMarkedKey = isMarked ? entries.find(isMarked)?.key : undefined
  const dividerKey = newSince ? entries.find(newSince.isFirst)?.key : undefined

  useEffect(() => {
    if (windowed) observebaseRows(listRef.current)
  })

  const publish = useAnchorPublisher("logs")
  const anchorIndex = useMemo(() => logIndex(entries), [entries])
  const reveal = useCallback(
    (key: string) => {
      const index = keys.indexOf(key)
      if (index < 0 || scrollElement === null) return
      if (windowed) {
        scrollElement.scrollTo({ top: offsets[index] ?? 0 })
        return
      }
      const row = Array.from(listRef.current?.children ?? []).find(
        (child) => child.getAttribute("data-key") === key
      )
      if (row) scrollWithin(scrollElement, row)
    },
    [keys, windowed, offsets, scrollElement]
  )
  useLayoutEffect(() => {
    const list = listRef.current
    if (scrollElement === null || list === null) {
      publish(null)
      return
    }
    const measure = () =>
      publish(
        logAnchorLayout(
          scrollElement,
          list,
          anchorIndex,
          { width, height },
          reveal
        )
      )
    measure()
    scrollElement.addEventListener("scroll", measure, { passive: true })
    const observer = new ResizeObserver(measure)
    observer.observe(scrollElement)
    observer.observe(list)
    return () => {
      scrollElement.removeEventListener("scroll", measure)
      observer.disconnect()
    }
  }, [
    publish,
    scrollElement,
    anchorIndex,
    range.start,
    range.end,
    reveal,
    width,
    height,
  ])

  const scrolledKey = useRef<string | null>(null)
  useEffect(() => {
    if (controlledKey === null) {
      scrolledKey.current = null
      return
    }
    if (scrolledKey.current === controlledKey || !scrollElement) return
    const index = keys.indexOf(controlledKey)
    if (index < 0) return
    scrolledKey.current = controlledKey
    if (!windowed) {
      const row = Array.from(listRef.current?.children ?? []).find(
        (child) => child.getAttribute("data-key") === controlledKey
      )
      if (row && typeof row.scrollIntoView === "function") {
        row.scrollIntoView({ block: "nearest" })
      }
      return
    }
    const top = offsets[index]
    const bottom = offsets[index + 1]
    if (top === undefined || bottom === undefined) return
    const hidden =
      top < scrollElement.scrollTop ||
      bottom > scrollElement.scrollTop + viewport
    if (hidden) scrollElement.scrollTo({ top })
  }, [controlledKey, keys, windowed, offsets, scrollElement, viewport])

  const centeredKey = useRef<string | null>(null)
  useLayoutEffect(() => {
    if (
      firstMarkedKey === undefined ||
      scrollElement === null ||
      viewport === 0 ||
      centeredKey.current === firstMarkedKey
    ) {
      return
    }
    const index = keys.indexOf(firstMarkedKey)
    const band = windowed
      ? { top: offsets[index], bottom: offsets[index + 1] }
      : markedBand(scrollElement, listRef.current)
    if (band.top === undefined || band.bottom === undefined) return
    centeredKey.current = firstMarkedKey
    scrollElement.scrollTo({
      top: Math.max(0, (band.top + band.bottom) / 2 - viewport / 2),
    })
  }, [firstMarkedKey, scrollElement, viewport, keys, windowed, offsets])

  return (
    <div
      className={cn(
        "flex flex-col",
        display.fontSize === "small" ? "text-11" : "text-xs"
      )}
      style={{ width, height }}
    >
      {display.controls ? <ControlsBar view={view} onChange={change} /> : null}
      {display.showCommonLabels && commonText !== "" ? (
        <p
          data-logs-common-labels=""
          className="shrink-0 border-b border-border px-2 py-1.5"
        >
          <span className="text-muted-foreground">Common labels </span>
          <span className="font-mono [overflow-wrap:anywhere]">
            {commonText}
          </span>
        </p>
      ) : null}
      {truncated ? (
        <p className="shrink-0 border-b border-border px-2 py-1.5 text-muted-foreground">
          Showing the {view.order === "oldest" ? "oldest" : "newest"}{" "}
          {maxEntries.toLocaleString("en")} lines.
        </p>
      ) : null}
      <div className="flex min-h-0 flex-1">
        <div
          ref={setScrollElement}
          className={cn(
            "min-h-0 min-w-0 flex-1 overflow-auto",
            columns !== undefined && "[scrollbar-gutter:stable]"
          )}
          onScroll={
            windowed
              ? (event) => setScrollTop(event.currentTarget.scrollTop)
              : undefined
          }
        >
          <ul
            ref={listRef}
            role="list"
            aria-label={`${panelTitle} log lines`}
            data-logs-count={entries.length}
            className="@container m-0 list-none p-0"
            onFocus={(event) => {
              const target = event.target
              if (!(target instanceof Element)) return
              const key = target.closest("li")?.getAttribute("data-key")
              if (key) setFocusedKey(key)
            }}
            onKeyDown={(event) => {
              if (event.ctrlKey || event.metaKey || event.altKey) return
              const step = event.key === "j" ? 1 : event.key === "k" ? -1 : 0
              if (step === 0) return
              const sibling = siblingRowButton(event.target, step)
              if (sibling === undefined) return
              event.preventDefault()
              sibling?.focus()
            }}
            style={
              windowed
                ? { paddingTop: range.before, paddingBottom: range.after }
                : undefined
            }
          >
            {rendered.map((entry, offset) => (
              <LogRow
                key={entry.key}
                entry={entry}
                fields={fields}
                zone={zone}
                wrap={view.wrap}
                showTime={view.showTime}
                showLabels={showsAttributes(display)}
                timePrecision={display.timePrecision}
                highlight={display.highlight}
                levelColumn={levelColumn}
                columns={columns}
                detailsMode={detailsMode}
                selected={entry.key === selected?.key}
                controlsId={detailsId ?? sidebarId}
                onSelect={select}
                marked={isMarked?.(entry) ?? false}
                arrived={isNew?.(entry) ?? false}
                divider={entry.key === dividerKey ? newSince?.label : undefined}
                detailActions={detailActions}
                commonLabels={commonLabels}
                setSize={windowed ? entries.length : undefined}
                posInSet={windowed ? range.start + offset + 1 : undefined}
                tabStop={entry.key === tabKey}
              />
            ))}
          </ul>
        </div>
        {detailsMode === "sidebar" && selected ? (
          <aside
            aria-label="Log line details"
            className="min-w-48 shrink-0 basis-2/5 overflow-auto border-l border-border"
          >
            <LogDetails
              details={selected.details}
              fields={fields}
              zone={zone}
              id={sidebarId}
              actions={detailActions?.({
                entry: selected,
                streamLabels: { ...commonLabels, ...selected.labels },
                fields,
              })}
            />
          </aside>
        ) : null}
      </div>
    </div>
  )
}

function firstBlockSize(
  sizes: readonly ResizeObserverSize[] | undefined
): number | undefined {
  return sizes?.[0]?.blockSize
}

const LogsPanel: PanelRenderer = ({
  panel,
  frames,
  fields,
  zone,
  display: rawDisplay,
  width,
  height,
}) => {
  const display = useMemo(() => logsDisplay(rawDisplay), [rawDisplay])
  const settings = [
    display.order,
    display.wrap,
    display.showTime,
    display.dedup,
  ].join("|")
  return (
    <LogsView
      key={settings}
      panelTitle={panel.title}
      frames={frames}
      fields={fields}
      zone={zone}
      display={display}
      width={width}
      height={height}
    />
  )
}

export default LogsPanel
