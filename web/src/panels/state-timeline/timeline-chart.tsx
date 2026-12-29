import {
  useCallback,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type PointerEvent,
  type RefObject,
} from "react"

import { ChevronLeftIcon, ChevronRightIcon } from "lucide-react"

import { AnnotationLayer } from "@/annotations/annotation-layer"
import { markerSpans } from "@/annotations/markers"
import type { Annotation } from "@/annotations/queries"
import { Button } from "@/components/ui/button"
import { timeTicks } from "@/lib/time-ticks"
import { useTheme } from "@/lib/theme"
import { cn } from "@/lib/utils"

import { rectWithin, surfaceOf, useAnchorPublisher } from "../anchor-layout"
import { resolveColor } from "../colors"
import { cssColorToRgb, type Rgb } from "../contrast"
import { CursorLine, useCursorLine } from "../cursor-line"
import { Legend, type LegendItem } from "../legend/legend"
import { capLegend, maxStateLegendEntries } from "../legend/legend-model"
import { LegendTable } from "../legend/legend-table"
import { rightLegendWidth } from "../legend/legend-width"
import type { SharedCursor } from "../shared-cursor"
import {
  emptySeriesState,
  useSeriesStore,
  visibleSeries,
} from "../timeseries/series-state"
import {
  labelWidth,
  rowHeight,
  timelineDisplay,
  timeToX,
} from "./timeline-layout"
import {
  withoutStates,
  type TimelineModel,
  type TimelineRow,
} from "./timeline-model"
import {
  type TimelinePlace,
  AnnotationMarks,
  Segments,
  textColors,
} from "./timeline-marks"
import { pageOf } from "./timeline-paging"
import { singleTooltipSegment, tooltipEntries } from "./timeline-tooltip"
import { TimelineTooltip } from "./timeline-tooltip-box"

const padX = 12
const padTop = 6
const xAxisHeight = 20
const pagerHeight = 32
const tickSpacing = 72
const tickEdgeGap = 20
const legendShare = 0.4
const fallbackBackdrop: Rgb = [255, 255, 255]
const noHidden: ReadonlySet<string> = new Set()

export type TimelineVariant = "segments" | "cells"

type TimelineOptions = ReturnType<typeof timelineDisplay>

type Hover = { row: number; at: number; x: number; y: number }

function RowLabels({
  rows,
  width,
  rowSize,
}: {
  rows: TimelineRow[]
  width: number
  rowSize: number
}) {
  return (
    <div aria-hidden="true" className="shrink-0" style={{ width }}>
      {rows.map((row) => (
        <div
          key={row.key}
          title={row.name}
          className="truncate pr-2 text-xs text-muted-foreground"
          style={{ height: rowSize, lineHeight: `${rowSize}px` }}
        >
          {row.name}
        </div>
      ))}
    </div>
  )
}

function TimeLabels({
  from,
  to,
  width,
  zone,
}: {
  from: number
  to: number
  width: number
  zone: string | undefined
}) {
  const ticks = useMemo(() => {
    const count = Math.max(2, Math.round(width))
    const xs = Array.from(
      { length: count },
      (_, index) => from + ((to - from) * index) / (count - 1)
    )
    return timeTicks(xs, Math.floor(width / tickSpacing), zone)
      .map((tick) => ({ ...tick, left: (tick.index / (count - 1)) * width }))
      .filter(
        (tick) => tick.left >= tickEdgeGap && tick.left <= width - tickEdgeGap
      )
  }, [from, to, width, zone])
  return (
    <div
      aria-hidden="true"
      className="relative text-xs text-muted-foreground tabular-nums"
      style={{ width, height: xAxisHeight }}
    >
      {ticks.map((tick) => (
        <span
          key={tick.index}
          className="absolute top-1 -translate-x-1/2 leading-4 whitespace-nowrap"
          style={{ left: tick.left }}
        >
          {tick.label}
        </span>
      ))}
    </div>
  )
}

function Pager({
  page,
  count,
  height,
  onChange,
}: {
  page: number
  count: number
  height: number
  onChange: (page: number) => void
}) {
  return (
    <div
      className="flex items-center justify-end gap-1 text-xs text-muted-foreground"
      style={{ height }}
    >
      <Button
        size="icon-xs"
        aria-label="Previous page"
        disabled={page === 0}
        onClick={() => onChange(page - 1)}
      >
        <ChevronLeftIcon aria-hidden="true" />
      </Button>
      <span aria-live="polite" className="tabular-nums">
        Page {page + 1} of {count}
      </span>
      <Button
        size="icon-xs"
        aria-label="Next page"
        disabled={page === count - 1}
        onClick={() => onChange(page + 1)}
      >
        <ChevronRightIcon aria-hidden="true" />
      </Button>
    </div>
  )
}

function useStateLegend(
  model: TimelineModel,
  wanted: boolean,
  stateKey: string
) {
  const stored = useSeriesStore((store) => store.panels[stateKey])
  const commitKeys = useSeriesStore((store) => store.commit)
  const toggleKey = useSeriesStore((store) => store.toggle)
  const keys = useMemo(
    () => model.states.map(({ text }) => text),
    [model.states]
  )
  const legendShown = wanted && keys.length > 0
  const hiddenStates = useMemo(
    () =>
      legendShown
        ? visibleSeries((stored ?? emptySeriesState).hidden, keys, true)
        : noHidden,
    [stored, keys, legendShown]
  )
  const toggle = useCallback(
    (key: string) => toggleKey(stateKey, key),
    [toggleKey, stateKey]
  )
  useLayoutEffect(() => {
    commitKeys(stateKey, keys)
  }, [commitKeys, stateKey, keys])

  const shown = useMemo(
    () => withoutStates(model, hiddenStates),
    [model, hiddenStates]
  )
  return { shown, legendShown, hiddenStates, toggle }
}

function useLegendHeight(measured: boolean, mode: "list" | "table") {
  const legendRef = useRef<HTMLDivElement>(null)
  const [legendHeight, setLegendHeight] = useState(0)
  useLayoutEffect(() => {
    const element = legendRef.current
    if (!element || !measured) return
    const observer = new ResizeObserver(() =>
      setLegendHeight(Math.ceil(element.getBoundingClientRect().height))
    )
    observer.observe(element)
    return () => observer.disconnect()
  }, [measured, mode])
  return { legendRef, legendHeight: measured ? legendHeight : 0 }
}

function StateLegend({
  states,
  mode,
  ...rest
}: {
  ref: RefObject<HTMLDivElement | null>
  states: TimelineModel["states"]
  mode: "list" | "table"
  hidden: ReadonlySet<string>
  placement: "right" | "bottom"
  available: number
  width: number
  onToggle: (key: string) => void
}) {
  const items: LegendItem[] = states.map((state) => ({
    key: state.text,
    label: state.text,
    color: state.color,
    line: "solid",
    style: "bars",
  }))
  const capped = capLegend(items, maxStateLegendEntries)
  const legendProps = {
    ...rest,
    items: capped.shown,
    more: capped.more,
    reducers: [],
    cells: capped.shown.map(() => []),
  }
  return mode === "table" ? (
    <LegendTable {...legendProps} />
  ) : (
    <Legend {...legendProps} />
  )
}

function hoverAt(
  x: number,
  y: number,
  at: number,
  rows: TimelineRow[],
  page: { start: number; items: TimelineRow[] },
  rowSize: number,
  options: TimelineOptions
): Hover | null {
  const onPage = Math.floor(y / rowSize)
  if (options.tooltip === "hidden" || onPage < 0 || onPage >= page.items.length)
    return null
  const row = page.start + onPage
  const target = rows[row]
  const listed =
    options.tooltip === "all"
      ? tooltipEntries(rows, at, {
          sort: options.tooltipSort,
          hideZeros: options.tooltipHideZeros,
        }).entries.length > 0
      : target !== undefined && singleTooltipSegment(target, at) !== null
  return listed ? { row, at, x, y } : null
}

function HoverTooltip({
  rows,
  hover,
  options,
  zone,
  width,
  height,
}: {
  rows: TimelineRow[]
  hover: Hover
  options: TimelineOptions
  zone: string | undefined
  width: number
  height: number
}) {
  const hovered = rows[hover.row]
  if (!hovered) return null
  const entries =
    options.tooltip === "all"
      ? tooltipEntries(rows, hover.at, {
          sort: options.tooltipSort,
          hideZeros: options.tooltipHideZeros,
        }).entries
      : null
  return (
    <TimelineTooltip
      name={hovered.name}
      segment={singleTooltipSegment(hovered, hover.at)}
      entries={entries}
      at={hover.at}
      zone={zone}
      hovered={hover.row}
      x={hover.x}
      y={hover.y}
      width={width}
      height={height}
      maxWidth={options.tooltipMaxWidth}
      maxHeight={options.tooltipMaxHeight}
    />
  )
}

function timelineRoom({
  width,
  height,
  legendWidth,
  rows,
}: {
  width: number
  height: number
  legendWidth: number
  rows: number
}) {
  const chartWidth = width - legendWidth
  const innerWidth = chartWidth - 2 * padX
  const labels = labelWidth(innerWidth)
  const plotWidth = innerWidth - labels
  const available = height - padTop - xAxisHeight
  return {
    legendWidth,
    chartWidth,
    labels,
    plotWidth,
    rowSize: rowHeight(available, rows),
    ready: rows > 0 && plotWidth > 0 && available > 0,
  }
}

function PlotOverlays({
  annotations,
  rows,
  hover,
  options,
  zone,
  place,
  height,
}: {
  annotations: readonly Annotation[] | undefined
  rows: TimelineRow[]
  hover: Hover | null
  options: TimelineOptions
  zone: string | undefined
  place: TimelinePlace
  height: number
}) {
  return (
    <>
      {annotations && annotations.length > 0 ? (
        <AnnotationLayer
          annotations={annotations}
          fromMs={place.from}
          toMs={place.to}
          left={0}
          top={0}
          width={place.plotWidth}
          height={height}
          zone={zone}
        />
      ) : null}
      {hover ? (
        <HoverTooltip
          rows={rows}
          hover={hover}
          options={options}
          zone={zone}
          width={place.plotWidth}
          height={height}
        />
      ) : null}
    </>
  )
}

export function TimelineChart({
  model,
  display,
  from,
  to,
  width,
  height,
  variant,
  cursor,
  stateKey,
  zone,
  annotations,
}: {
  model: TimelineModel
  display: Record<string, unknown>
  from: number
  to: number
  width: number
  height: number
  variant: TimelineVariant
  cursor: SharedCursor
  stateKey: string
  zone: string | undefined
  annotations?: readonly Annotation[] | undefined
}) {
  const { resolved: theme } = useTheme()
  const [hover, setHover] = useState<Hover | null>(null)
  const [requestedPage, setRequestedPage] = useState(0)
  const options = useMemo(() => timelineDisplay(display), [display])
  const mode = options.showValues
  const cells = variant === "cells"

  const { shown, legendShown, hiddenStates, toggle } = useStateLegend(
    model,
    options.legend !== "hidden",
    stateKey
  )
  const colors = useMemo(
    () => {
      const backdrop =
        cssColorToRgb(resolveColor("var(--background)")) ?? fallbackBackdrop
      return textColors(shown, mode, backdrop)
    },
    // eslint-disable-next-line react-hooks/exhaustive-deps -- resolveColor reads the live theme tokens, so a theme flip must recompute
    [shown, mode, theme]
  )

  const rightLegend = legendShown && options.legend === "right"
  const bottomLegend = legendShown && options.legend === "bottom"
  const legendMode = options.legendMode ?? "list"
  const { legendRef, legendHeight } = useLegendHeight(bottomLegend, legendMode)
  const paged = useMemo(
    () => pageOf(shown.rows, options.perPage, requestedPage),
    [shown.rows, options.perPage, requestedPage]
  )
  const pageRows = paged.items
  const pager = paged.count > 1
  const rows = pageRows.length
  const segments = pageRows.reduce((sum, row) => sum + row.segments.length, 0)
  const { legendWidth, chartWidth, labels, plotWidth, rowSize, ready } =
    timelineRoom({
      width,
      height: height - legendHeight - (pager ? pagerHeight : 0),
      legendWidth: rightLegend
        ? rightLegendWidth(null, width, options.legendWidth)
        : 0,
      rows,
    })
  const plotHeight = rowSize * rows
  const markers = useMemo(
    () =>
      annotations
        ? markerSpans(annotations, { fromMs: from, toMs: to, width: plotWidth })
        : [],
    [annotations, from, to, plotWidth]
  )
  const { lineRef, move: moveCursor } = useCursorLine(cursor, (x) =>
    timeToX(x, from, to, plotWidth)
  )
  const plotRef = useRef<SVGSVGElement>(null)
  const publish = useAnchorPublisher(
    cells ? "status-history" : "state-timeline"
  )
  useLayoutEffect(() => {
    const element = plotRef.current
    if (element === null) {
      publish(null)
      return
    }
    publish({
      body: { width, height },
      plot: rectWithin(element, surfaceOf(element)),
      range: { from, to },
      rowHeight: rowSize,
      rows: pageRows,
    })
  }, [publish, ready, width, height, from, to, rowSize, pageRows, chartWidth])

  const place = { from, to, plotWidth, rowSize }

  function move(event: PointerEvent<SVGSVGElement>) {
    const box = event.currentTarget.getBoundingClientRect()
    const x = event.clientX - box.left
    const at = from + (x / plotWidth) * Math.max(1, to - from)
    moveCursor(at)
    setHover(
      hoverAt(
        x,
        event.clientY - box.top,
        at,
        shown.rows,
        paged,
        rowSize,
        options
      )
    )
  }

  return (
    <div
      data-rows={rows}
      data-segments={segments}
      data-states={model.states.length}
      className={cn("flex", rightLegend ? "flex-row" : "flex-col")}
      style={{ width, height }}
    >
      <div
        className="flex shrink-0 flex-col"
        style={{
          width: chartWidth,
          padding: `${padTop}px ${padX}px 0`,
        }}
      >
        {ready ? (
          <>
            <div className="flex">
              <RowLabels rows={pageRows} width={labels} rowSize={rowSize} />
              <div className="relative" style={{ width: plotWidth }}>
                <svg
                  ref={plotRef}
                  role="img"
                  aria-label={`${rows} rows of states over time`}
                  width={plotWidth}
                  height={plotHeight}
                  className="block cursor-crosshair"
                  onPointerMove={move}
                  onPointerLeave={() => {
                    setHover(null)
                    moveCursor(null)
                  }}
                >
                  <Segments
                    rows={pageRows}
                    options={options}
                    colors={colors}
                    cells={cells}
                    place={place}
                  />
                  <AnnotationMarks markers={markers} height={plotHeight} />
                </svg>
                <CursorLine lineRef={lineRef} height={plotHeight} />
                <PlotOverlays
                  annotations={annotations}
                  rows={shown.rows}
                  hover={hover}
                  options={options}
                  zone={zone}
                  place={place}
                  height={plotHeight}
                />
              </div>
            </div>
            <div style={{ marginLeft: labels }}>
              <TimeLabels from={from} to={to} width={plotWidth} zone={zone} />
            </div>
            {pager ? (
              <Pager
                page={paged.page}
                count={paged.count}
                height={pagerHeight}
                onChange={(next) => {
                  setHover(null)
                  setRequestedPage(next)
                }}
              />
            ) : null}
          </>
        ) : null}
      </div>
      {legendShown && ready ? (
        <StateLegend
          ref={legendRef}
          states={model.states}
          mode={legendMode}
          hidden={hiddenStates}
          placement={rightLegend ? "right" : "bottom"}
          available={height * legendShare}
          width={legendWidth}
          onToggle={toggle}
        />
      ) : null}
    </div>
  )
}
