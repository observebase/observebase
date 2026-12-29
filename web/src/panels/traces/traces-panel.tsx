import { useId, useMemo, useRef, useState, type ReactNode } from "react"

import { zonedDateTimeMs } from "@/lib/time"
import { wholeTrace, type Zoom } from "@/traces/minimap"

import type { PanelRenderer } from "../types"
import { rowId, type FoldGroup } from "./fold"
import { SpanAttributes } from "./span-details"
import { spanFilters, type SpanFilters } from "./span-filters"
import { traceModel, type SpanAttribute } from "./trace-model"
import { TraceRuler } from "./trace-ruler"
import { switcherHeight, TraceSwitcher } from "./trace-switcher"
import { TraceTreeItem } from "./trace-tree-item"
import { useDetailHeight, useOpenSpanScroll } from "./use-open-span-scroll"
import { useRowFocus } from "./use-row-focus"
import { useSpanAnchors } from "./use-span-anchors"
import { useTraceRows } from "./use-trace-rows"
import { useTraceState } from "./use-trace-state"

export { kindLine, SpanDetails } from "./span-details"
export { spanColumns } from "./trace-rows"
export { DragSelection, useZoomDrag } from "./zoom-drag"

export type TraceSearchLink = { uid: string; q: string }

export type SearchLink = (
  attribute: SpanAttribute,
  negate: boolean
) => TraceSearchLink | null

export type TraceViewProps = {
  model: Extract<ReturnType<typeof traceModel>, { reason: null }>
  filters: SpanFilters
  zone: string | undefined
  width: number
  height: number
  attributes: "inline" | "external"
  detailsId?: string
  openId?: string | null
  onOpenIdChange?: (id: string | null) => void
  collapsed?: ReadonlySet<string>
  onCollapsedChange?: (collapsed: ReadonlySet<string>) => void
  toolbar?: ReactNode
  highlighted?: ReadonlySet<string> | null
  criticalPathIds?: ReadonlySet<string>
  dimmed?: ReadonlySet<string>
  zoom?: Zoom
  onZoom?: (zoom: Zoom) => void
  header?: boolean
  fold?: ReadonlyMap<string, FoldGroup>
}

export type TraceLinkTarget = { ds: string; from: string; to: string }

function TraceHeader({ model, zone }: Pick<TraceViewProps, "model" | "zone">) {
  return (
    <div className="shrink-0 border-b border-border px-2 py-1.5">
      <p className="truncate text-sm font-medium text-foreground">
        {[model.rootService, model.rootOperation].filter(Boolean).join(" ")}
      </p>
      <p className="flex flex-wrap gap-x-3 text-xs text-muted-foreground">
        <span>
          Trace <span className="font-mono">{model.traceId || "-"}</span>
        </span>
        <time dateTime={new Date(model.start).toISOString()}>
          {zonedDateTimeMs(model.start, zone)}
        </time>
        <span className="tabular-nums">
          {model.formatDuration(model.duration)}
        </span>
      </p>
    </div>
  )
}

export function TraceView(props: TraceViewProps) {
  const { model, filters, zone, width, height, toolbar } = props
  const listRef = useRef<HTMLDivElement>(null)
  const ownDetailsId = useId()
  const detailsId = props.detailsId ?? ownDetailsId
  const zoom = props.zoom ?? wholeTrace
  const state = useTraceState(props)
  const { openId } = state
  const traceRows = useTraceRows(props, state)
  const { filtered, rows, range, inline } = traceRows
  const detailRef = useDetailHeight(openId, traceRows)
  useOpenSpanScroll(listRef, openId, props.openId, traceRows, height)
  const { tabStopId, open, onKeyDown } = useRowFocus(
    listRef,
    state,
    traceRows,
    height
  )
  useSpanAnchors(listRef, state, traceRows, width, height)
  const highlighting = {
    matchedIds: props.highlighted ?? filtered.matched,
    needle: props.highlighted ? filters.search : "",
    criticalPathIds: props.criticalPathIds,
    dimmed: props.dimmed,
  }

  return (
    <div className="flex flex-col" style={{ width, height }}>
      {props.header === false ? null : (
        <TraceHeader model={model} zone={zone} />
      )}
      {toolbar}
      {[...model.notes, ...filtered.notes].map((note) => (
        <p
          key={note}
          className="shrink-0 border-b border-border px-2 py-1.5 text-xs text-muted-foreground"
        >
          {note}
        </p>
      ))}
      <div className="flex min-h-0 flex-1">
        <div
          ref={listRef}
          className="min-h-0 min-w-0 flex-1 overflow-auto"
          onScroll={(event) =>
            traceRows.setScrollTop(event.currentTarget.scrollTop)
          }
        >
          <TraceRuler model={model} zoom={zoom} onZoom={props.onZoom} />
          <ul
            role="tree"
            aria-label={`Spans of trace ${model.traceId.slice(0, 8)}, ${filtered.spans.length.toLocaleString("en")} spans`}
            data-span-count={rows.length}
            className="m-0 list-none p-0"
            style={{ paddingTop: range.before, paddingBottom: range.after }}
            onKeyDown={onKeyDown}
          >
            {rows.slice(range.start, range.end).map((row) => {
              const id = rowId(row)
              return (
                <TraceTreeItem
                  key={id}
                  row={row}
                  model={model}
                  state={state}
                  highlighting={highlighting}
                  zoom={zoom}
                  tabStop={id === tabStopId}
                  detailsId={detailsId}
                  onOpen={open}
                >
                  {inline && row.kind === "span" ? (
                    <SpanAttributes
                      ref={detailRef}
                      id={detailsId}
                      span={row.span}
                      formatDuration={model.formatDuration}
                      className="border-t border-border px-2 py-2"
                    />
                  ) : null}
                </TraceTreeItem>
              )
            })}
          </ul>
        </div>
      </div>
    </div>
  )
}

const TracesPanel: PanelRenderer = ({
  panel,
  frames,
  fields,
  display,
  zone,
  links,
  width,
  height,
}) => {
  const [traceIndex, setTraceIndex] = useState(0)
  const model = useMemo(
    () => traceModel(frames, fields, { traceIndex }),
    [frames, fields, traceIndex]
  )
  const filters = useMemo(() => spanFilters(display), [display])
  if (model.reason !== null) {
    return (
      <div
        className="flex items-center justify-center p-4 text-center text-xs text-muted-foreground"
        style={{ width, height }}
      >
        {model.reason}
      </div>
    )
  }
  const range =
    links.from !== undefined && links.to !== undefined
      ? { from: links.from, to: links.to }
      : undefined
  return (
    <div className="flex flex-col" style={{ width, height }}>
      <TraceSwitcher
        index={model.traceIndex}
        count={model.traceCount}
        traceId={model.traceId}
        datasource={panel.datasource ?? ""}
        range={range}
        onChange={setTraceIndex}
      />
      <TraceView
        key={model.traceId}
        model={model}
        filters={filters}
        zone={zone}
        width={width}
        height={Math.max(height - switcherHeight, 0)}
        attributes="inline"
      />
    </div>
  )
}

export default TracesPanel
