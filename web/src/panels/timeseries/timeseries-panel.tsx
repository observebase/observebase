import { useCallback, useLayoutEffect, useMemo, useRef, useState } from "react"
import uPlot from "uplot"
import "uplot/dist/uPlot.min.css"

import { useAnnotationActions } from "@/annotations/actions"
import { AnnotationLayer } from "@/annotations/annotation-layer"
import type { AnnotateRange } from "@/annotations/gesture"
import type { PlotPlace } from "@/annotations/markers-plugin"
import type { Annotation } from "@/annotations/queries"
import type { PanelDataMeta } from "@/dashboards/queries"
import { zonedDateTime } from "@/lib/time"
import { cn } from "@/lib/utils"

import type { FieldConfig } from "../field-config"
import { dataRenderers } from "../index"
import type { PanelRenderer, PanelRendererProps } from "../types"
import { Unsupported } from "../unsupported"
import { alignFrames, type AlignedFrames } from "./align"
import { Legend, type LegendItem } from "../legend/legend"
import { LegendTable } from "../legend/legend-table"
import { ghostsDrawn, plotStateFor, timeAxis, type XAxis } from "./plot-model"
import { type TooltipSeries } from "./plugins"
import { breakingGaps, shapeNulls } from "./gaps"
import { pairedAt } from "./paired"
import {
  firstStackMode,
  scaleOf,
  timeseriesDisplay,
  type TimeseriesDisplay,
} from "./series-config"
import {
  modelFor,
  exemplarLayerFor,
  noExemplars,
  type Model,
} from "./chart-model"
import type { Latest } from "./create-plot"
import { useChartSeries, type ShownLabel } from "./use-chart-series"
import { useChartLegend, type LegendState } from "./use-chart-legend"
import { usePlot, usePlotLookKey } from "./use-plot"
import { usePlotAnchors } from "./use-plot-anchors"
import "./timeseries.css"

const legendShare = 0.4
const noteHeight = 16
const noAnnotations: readonly Annotation[] = []

function samePlace(a: PlotPlace | null, b: PlotPlace | null): boolean {
  return (
    a === b ||
    (a !== null &&
      b !== null &&
      a.left === b.left &&
      a.top === b.top &&
      a.width === b.width &&
      a.height === b.height &&
      a.fromMs === b.fromMs &&
      a.toMs === b.toMs)
  )
}

export type ChartProps = PanelRendererProps & {
  aligned: AlignedFrames
  configs: FieldConfig[]
  xAxis?: XAxis
  draw?: uPlot.Plugin
  painted?: number
  rowColor?: ((row: number) => string | undefined) | undefined
}

function useAnnotate(panelId: string) {
  const actions = useAnnotationActions()
  return useMemo(
    () =>
      actions?.canAdd
        ? (range: AnnotateRange) => actions.add({ ...range, panelId })
        : undefined,
    [actions, panelId]
  )
}

const axisKeys = ["left", "right", "hidden"] as const

function chartLabel({
  title,
  model,
  exemplarCount,
  xAxis,
  meta,
  zone,
}: {
  title: string
  model: Model
  exemplarCount: number
  xAxis: XAxis
  meta: PanelDataMeta
  zone: string | undefined
}): string {
  const axisLabels = axisKeys.flatMap((name) => model.axes[name]?.label ?? [])
  const exemplarSuffix =
    exemplarCount > 0
      ? `, ${exemplarCount} ${exemplarCount === 1 ? "exemplar" : "exemplars"}`
      : ""
  const plotName =
    xAxis.kind === "time"
      ? `${title}: ${model.series.length} series${exemplarSuffix}, ${zonedDateTime(meta.from, zone)} to ${zonedDateTime(meta.to, zone)}`
      : `${title}: ${model.series.length} series`
  return axisLabels.length > 0
    ? `${plotName}, axes: ${axisLabels.join(", ")}`
    : plotName
}

function ChartLegend({
  legend,
  shownLabel,
  options,
  available,
  onToggle,
}: {
  legend: LegendState
  shownLabel: ShownLabel
  options: TimeseriesDisplay
  available: number
  onToggle: (key: string) => void
}) {
  const reducers = options.legendValues
  const items: LegendItem[] = legend.listed.map((entry) => ({
    key: entry.key,
    label: shownLabel(entry),
    color: entry.color,
    line: entry.line,
    style: entry.style,
  }))
  const legendProps = {
    ref: legend.ref,
    items,
    hidden: legend.hidden,
    placement: legend.placement,
    reducers,
    cells: legend.cells,
    available,
    width: legend.width,
    onToggle,
  } as const
  return legend.mode === "table" ? (
    <LegendTable
      {...legendProps}
      {...(options.legendSortBy === undefined
        ? {}
        : { sortBy: options.legendSortBy })}
      sortDesc={options.legendSortDesc}
    />
  ) : (
    <Legend {...legendProps} />
  )
}

export function TimeseriesChart({
  panel,
  display,
  zone,
  meta,
  width,
  height,
  stateScope,
  cursor,
  onTimeRangeSelect,
  aligned,
  configs,
  xAxis = timeAxis,
  draw,
  painted,
  rowColor,
  exemplars,
  annotations = noAnnotations,
}: ChartProps) {
  const annotate = useAnnotate(panel.id)
  const hostRef = useRef<HTMLDivElement>(null)
  const containerRef = useRef<HTMLDivElement>(null)
  const [place, setPlace] = useState<PlotPlace | null>(null)
  const onPlace = useCallback(
    (next: PlotPlace | null) =>
      setPlace((current) => (samePlace(current, next) ? current : next)),
    []
  )

  const options = useMemo(() => timeseriesDisplay(display), [display])
  const { series, keys, storedHidden, toggle, shownLabel } = useChartSeries(
    panel,
    stateScope,
    aligned,
    configs
  )
  const legend = useChartLegend(
    { series, keys, storedHidden, shownLabel },
    options,
    width
  )
  const { hidden } = legend
  const chartWidth = width - legend.width
  const exemplarsDrawn = xAxis.kind === "time" && draw === undefined
  const exemplarsTruncated =
    exemplarsDrawn && meta.queries.some((q) => q.exemplars === "truncated")
  const chartHeight = Math.max(
    0,
    height - legend.height - (exemplarsTruncated ? noteHeight : 0)
  )
  const ready = chartWidth > 0 && chartHeight > 0
  const ghosts = useMemo(
    () => ghostsDrawn(series, aligned.ghosts),
    [series, aligned.ghosts]
  )

  const { state, entries } = useMemo(() => {
    const { state, below, stacked } = plotStateFor(
      aligned.xs,
      ghosts,
      series,
      hidden
    )
    return {
      state,
      entries: series.map((entry, index): TooltipSeries => ({
        label: shownLabel(entry),
        color: entry.color,
        line: entry.line,
        style: entry.style,
        scale: scaleOf[entry.axis],
        config: entry.config,
        values: entry.values,
        nonFinite: entry.nonFinite,
        stacked: pairedAt(stacked, index),
        below: pairedAt(below, index),
        hideInTooltip: entry.config.hideInTooltip,
        rowColor,
      })),
    }
  }, [aligned.xs, ghosts, series, shownLabel, hidden, rowColor])

  const exemplarLayer = useMemo(
    () =>
      exemplarsDrawn
        ? exemplarLayerFor(exemplars ?? [], aligned, series, meta)
        : noExemplars,
    [exemplarsDrawn, exemplars, aligned, series, meta]
  )

  const model = modelFor(
    panel,
    series,
    ghosts.length,
    options,
    draw !== undefined,
    draw === undefined ? 0 : (painted ?? series.length)
  )

  const drawn: Latest = {
    model,
    state,
    entries,
    exemplars: exemplarLayer,
    meta,
    width: chartWidth,
    chartHeight,
    onTimeRangeSelect,
    annotations,
    annotate,
  }
  const latest = useRef(drawn)
  useLayoutEffect(() => {
    latest.current = drawn
  })
  const anchors = usePlotAnchors(latest, aligned, {
    drawn: exemplarsDrawn,
    width,
    height,
  })
  usePlot(hostRef, containerRef, latest, {
    drawn,
    ready,
    lookKey: usePlotLookKey(panel, display, configs, model),
    cursor,
    xAxis,
    zone,
    draw,
    onPlace,
    anchors,
  })

  const axisNames = axisKeys.filter((name) => model.axes[name])

  return (
    <div
      ref={hostRef}
      className={cn(
        "relative flex",
        legend.shown && legend.placement === "right" ? "flex-row" : "flex-col"
      )}
      style={{ width, height }}
    >
      <div className="flex shrink-0 flex-col" style={{ width: chartWidth }}>
        <div
          className="relative shrink-0"
          style={{ width: chartWidth, height: chartHeight }}
        >
          <div
            ref={containerRef}
            role="img"
            aria-label={chartLabel({
              title: panel.title,
              model,
              exemplarCount: exemplarLayer.points.length,
              xAxis,
              meta,
              zone,
            })}
            data-axes={axisNames.join(" ")}
            data-series={series.length}
            data-ghosts={ghosts.length}
            data-stack={firstStackMode(series)}
            className="ts-chart shrink-0 overflow-hidden"
            style={{ width: chartWidth, height: chartHeight }}
          />
          {place && annotations.length > 0 ? (
            <AnnotationLayer annotations={annotations} {...place} zone={zone} />
          ) : null}
        </div>
        {exemplarsTruncated ? (
          <p
            className="truncate text-xs leading-4 text-muted-foreground"
            style={{ height: noteHeight }}
          >
            Showing the newest 2,000 exemplars.
          </p>
        ) : null}
      </div>
      {legend.shown ? (
        <ChartLegend
          legend={legend}
          shownLabel={shownLabel}
          options={options}
          available={height * legendShare}
          onToggle={toggle}
        />
      ) : null}
    </div>
  )
}

const TimeseriesPanel: PanelRenderer = (props) => {
  const { frames, ghostFrames, fields, meta } = props
  const placed = useMemo(
    () => alignFrames(frames, fields.displayName, ghostFrames),
    [frames, fields, ghostFrames]
  )
  const configs = useMemo(
    () =>
      placed.series.map(({ frame, field }) =>
        breakingGaps(fields.configFor(frame, field))
      ),
    [placed.series, fields]
  )
  const aligned = useMemo(
    () => shapeNulls(placed, configs, meta),
    [placed, configs, meta]
  )
  if (aligned.series.length === 0 || aligned.xs.length === 0) {
    const Table = dataRenderers.table
    return Table ? <Table {...props} /> : <Unsupported />
  }
  return <TimeseriesChart {...props} aligned={aligned} configs={configs} />
}

export default TimeseriesPanel
