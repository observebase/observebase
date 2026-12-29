import {
  memo,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type CSSProperties,
  type MouseEvent,
} from "react"

import { useElementSize } from "@/lib/use-element-size"
import { formatValue } from "@/lib/units"
import { cn } from "@/lib/utils"

import { rectWithin, surfaceOf, useAnchorPublisher } from "../anchor-layout"
import { useSeriesLegend } from "../legend/use-series-legend"
import type { PanelRenderer } from "../types"
import { scalePosition } from "../value-axis"
import {
  histogramEntries,
  histogramModel,
  histogramOptions,
  labelStride,
  legendEntries,
  tooltipSeries,
  valueTicks,
  type HistogramHover,
  type HistogramModel,
  type HistogramOptions,
} from "./histogram-model"

const padTop = 8
const padLeft = 4
const padRight = 12
const xAxisHeight = 24
const legendHeight = 28
const tickSpacing = 28
const characterWidth = 7
const labelGap = 12
const tooltipOffset = 12
const minGapBucketWidth = 3
const axisLabelThickness = 18

type Hover = HistogramHover & { x: number; y: number }

function bucketText(
  model: HistogramModel,
  index: number,
  format: (edge: number) => string
): string {
  const low = model.edges[index]
  const high = model.edges[index + 1]
  if (low === undefined || high === undefined) return ""
  return `${format(low)} - ${format(high)}`
}

const Bars = memo(function Bars({
  model,
  min,
  max,
  ticks,
  plotWidth,
  hovered,
}: {
  model: HistogramModel
  min: number
  max: number
  ticks: number[]
  plotWidth: number
  hovered: number | null
}) {
  const buckets = model.edges.length - 1
  const bucketWidth = plotWidth / buckets
  const gap = bucketWidth >= minGapBucketWidth ? 1 : 0
  const { settings, color } = model.axis
  const position = (value: number) =>
    scalePosition(value, min, max, model.scale) * 100
  const borderX = settings.side === "end" ? plotWidth : 0
  return (
    <>
      {settings.grid
        ? ticks.map((tick) => (
            <line
              key={tick}
              x1={0}
              x2={plotWidth}
              y1={100 - position(tick)}
              y2={100 - position(tick)}
              vectorEffect="non-scaling-stroke"
              style={{ stroke: "var(--border)", strokeWidth: 1 }}
            />
          ))
        : null}
      {Array.from({ length: buckets }, (_, index) => (
        <g
          key={index}
          style={{
            opacity: hovered !== null && hovered !== index ? 0.5 : 1,
          }}
        >
          {model.series.map((series, seriesIndex) => {
            const bar = model.bars[seriesIndex]?.[index]
            if (series.counts[index] === 0 || bar === undefined) return null
            const { start, end } = bar
            const low = position(start)
            const high = position(end)
            const style: CSSProperties = {
              fill: series.color,
              fillOpacity: series.fillOpacity,
              stroke: series.borderWidth > 0 ? series.color : "none",
              strokeWidth: series.borderWidth,
            }
            return (
              <rect
                key={series.key}
                data-series={series.key}
                x={index * bucketWidth + gap / 2}
                width={bucketWidth - gap}
                y={100 - high}
                height={Math.max(0, high - low)}
                vectorEffect="non-scaling-stroke"
                style={style}
              />
            )
          })}
        </g>
      ))}
      {settings.border && settings.side !== "hidden" ? (
        <line
          data-part="axis-border"
          x1={borderX}
          x2={borderX}
          y1={0}
          y2={100}
          vectorEffect="non-scaling-stroke"
          style={{ stroke: color ?? "var(--muted-foreground)", strokeWidth: 1 }}
        />
      ) : null}
    </>
  )
})

function YLabels({
  labels,
  min,
  max,
  model,
  width,
  label,
  color,
  atEnd,
}: {
  labels: { tick: number; text: string }[]
  min: number
  max: number
  model: HistogramModel
  width: number
  label: string | undefined
  color: string | null
  atEnd: boolean
}) {
  return (
    <div
      aria-hidden="true"
      className="relative shrink-0 text-xs tabular-nums"
      style={{ width, color: color ?? "var(--muted-foreground)" }}
    >
      {labels.map(({ tick, text }) => (
        <span
          key={tick}
          className={cn(
            "absolute translate-y-1/2 leading-4",
            atEnd ? "left-2" : "right-2"
          )}
          style={{
            bottom: `${scalePosition(tick, min, max, model.scale) * 100}%`,
          }}
        >
          {text}
        </span>
      ))}
      {label ? (
        <span
          data-part="axis-label"
          className="absolute top-0 h-full text-center leading-[18px] whitespace-nowrap"
          style={{
            writingMode: "vertical-rl",
            transform: atEnd ? undefined : "rotate(180deg)",
            [atEnd ? "right" : "left"]: 0,
          }}
        >
          {label}
        </span>
      ) : null}
    </div>
  )
}

function XLabels({
  labels,
  plotWidth,
  offset,
}: {
  labels: string[]
  plotWidth: number
  offset: number
}) {
  const widest = Math.max(0, ...labels.map((label) => label.length))
  const stride = labelStride(
    labels.length,
    plotWidth,
    widest * characterWidth + labelGap
  )
  const shown: { index: number; label: string }[] = []
  labels.forEach((label, index) => {
    if (index % stride !== 0) return
    const half = (label.length * characterWidth) / 2
    const center = (index * plotWidth) / (labels.length - 1)
    if (center - half < -offset || center + half > plotWidth + padRight) return
    if (shown.at(-1)?.label === label) return
    shown.push({ index, label })
  })
  return (
    <div
      aria-hidden="true"
      className="relative shrink-0 text-xs text-muted-foreground tabular-nums"
      style={{ marginLeft: offset, width: plotWidth, height: xAxisHeight }}
    >
      {shown.map(({ index, label }) => (
        <span
          key={index}
          className="absolute top-2 -translate-x-1/2 leading-4 whitespace-nowrap"
          style={{ left: (index * plotWidth) / (labels.length - 1) }}
        >
          {label}
        </span>
      ))}
    </div>
  )
}

function Tooltip({
  model,
  hover,
  plotWidth,
  format,
  options,
}: {
  model: HistogramModel
  hover: Hover
  plotWidth: number
  format: (edge: number) => string
  options: HistogramOptions
}) {
  const onRight = hover.x > plotWidth / 2
  const { rows, total } = tooltipSeries(model, hover, options)
  const all = options.tooltip === "all"
  const listed = all && model.series.length < 2 ? [] : rows
  if (model.series.length === 0 || (listed.length === 0 && !all)) return null
  return (
    <div
      role="tooltip"
      className="pointer-events-none absolute z-10 min-w-36 overflow-hidden rounded-control border border-border bg-popover px-2 py-1.5 text-xs text-popover-foreground"
      style={{
        top: Math.max(0, hover.y - tooltipOffset),
        maxWidth: options.tooltipMaxWidth,
        maxHeight: options.tooltipMaxHeight,
        ...(onRight
          ? { right: plotWidth - hover.x + tooltipOffset }
          : { left: hover.x + tooltipOffset }),
      }}
    >
      <div className="mb-1 text-muted-foreground tabular-nums">
        {bucketText(model, hover.index, format)}
      </div>
      {listed.map(({ index }) => {
        const series = model.series[index]
        if (series === undefined) return null
        return (
          <div key={series.key} className="flex items-center gap-1.5">
            <span
              aria-hidden="true"
              className="size-2 shrink-0"
              style={{ backgroundColor: series.color }}
            />
            <span className="min-w-0 flex-1 truncate">{series.name}</span>
            <span className="tabular-nums">{series.counts[hover.index]}</span>
          </div>
        )
      })}
      {all ? (
        <div className="flex justify-between gap-3 font-medium">
          <span>Total</span>
          <span className="tabular-nums">{total}</span>
        </div>
      ) : null}
    </div>
  )
}

function axisRoom(
  settings: HistogramModel["axis"]["settings"],
  labels: readonly string[]
): { leftWidth: number; rightWidth: number } {
  if (settings.side === "hidden") return { leftWidth: padLeft, rightWidth: 0 }
  const labelsWidth =
    padLeft +
    Math.max(0, ...labels.map((text) => text.length)) * characterWidth +
    labelGap
  const axisWidth =
    (settings.width ?? labelsWidth) + (settings.label ? axisLabelThickness : 0)
  return settings.side === "end"
    ? { leftWidth: padLeft, rightWidth: axisWidth }
    : { leftWidth: axisWidth, rightWidth: 0 }
}

function hoverAt(event: MouseEvent<HTMLDivElement>, buckets: number): Hover {
  const box = event.currentTarget.getBoundingClientRect()
  const x = event.clientX - box.left
  const index = Math.min(
    buckets - 1,
    Math.max(0, Math.floor((x / box.width) * buckets))
  )
  const target = event.target
  const series =
    target instanceof Element
      ? (target.closest("[data-series]")?.getAttribute("data-series") ?? null)
      : null
  return { index, series, x, y: event.clientY - box.top }
}

const HistogramPanel: PanelRenderer = ({
  panel,
  frames,
  fields,
  display,
  width,
  height,
  stateScope,
}) => {
  const [hover, setHover] = useState<Hover | null>(null)
  const options = useMemo(() => histogramOptions(display), [display])
  const entries = useMemo(
    () => histogramEntries(frames, fields, options.combine),
    [frames, fields, options.combine]
  )
  const legend = useSeriesLegend({
    stateKey: `${stateScope}:${panel.id}`,
    entries: useMemo(() => legendEntries(entries), [entries]),
    options,
    width,
    height,
  })
  const model = useMemo(
    () => histogramModel(entries, display, legend.hidden),
    [entries, display, legend.hidden]
  )
  const buckets = Math.max(0, model.edges.length - 1)
  const { ref: plotRef, size: measured } = useElementSize<HTMLDivElement>()
  const estimatedHeight =
    height -
    padTop -
    xAxisHeight -
    (legend.placement === "bottom" ? legendHeight : 0)
  const plotHeight = measured?.height ?? estimatedHeight
  const axis = useMemo(
    () => valueTicks(model, plotHeight / tickSpacing),
    [model, plotHeight]
  )
  const labels = useMemo(
    () =>
      axis.ticks.map((tick) => ({
        tick,
        text:
          model.stack === "percent"
            ? formatValue(tick, "percent", 0)
            : String(tick),
      })),
    [axis.ticks, model.stack]
  )
  const { settings } = model.axis
  const atEnd = settings.side === "end"
  const atStart = settings.side === "start"
  const { leftWidth, rightWidth } = axisRoom(
    settings,
    labels.map(({ text }) => text)
  )
  const plotWidth = width - legend.width - leftWidth - rightWidth - padRight
  const format = model.format
  const edgeLabels = useMemo(
    () => model.edges.map(format),
    [model.edges, format]
  )
  const ready = buckets > 0 && plotWidth > 0 && estimatedHeight > 0
  const svgRef = useRef<SVGSVGElement>(null)
  const publish = useAnchorPublisher("histogram")
  useLayoutEffect(() => {
    const element = svgRef.current
    if (element === null) {
      publish(null)
      return
    }
    const { x, y } = rectWithin(element, surfaceOf(element))
    publish({
      body: { width, height },
      origin: { x, y },
      plot: { width: plotWidth, height: plotHeight },
      edges: model.edges,
      format,
    })
  }, [
    publish,
    ready,
    width,
    height,
    plotWidth,
    plotHeight,
    leftWidth,
    model.edges,
    format,
  ])

  const yLabels = (
    <YLabels
      labels={labels}
      min={axis.min}
      max={axis.max}
      model={model}
      width={atEnd ? rightWidth : leftWidth}
      label={settings.label}
      color={model.axis.color}
      atEnd={atEnd}
    />
  )

  return (
    <div
      data-buckets={buckets}
      data-series={model.series.length}
      data-legend={legend.placement ?? "hidden"}
      className={cn(
        "flex",
        legend.placement === "right" ? "flex-row" : "flex-col"
      )}
      style={{ width, height }}
    >
      {ready ? (
        <>
          <div className="flex min-h-0 min-w-0 flex-1 flex-col">
            <div
              className="flex min-h-0 flex-1"
              style={{ paddingTop: padTop, paddingRight: padRight }}
            >
              {atStart ? yLabels : <div style={{ width: padLeft }} />}
              <div
                ref={plotRef}
                className="relative min-w-0 flex-1"
                onMouseMove={(event) => setHover(hoverAt(event, buckets))}
                onMouseLeave={() => setHover(null)}
              >
                <svg
                  ref={svgRef}
                  role="img"
                  aria-label={`Histogram of ${model.total} values in ${buckets} buckets`}
                  viewBox={`0 0 ${plotWidth} 100`}
                  preserveAspectRatio="none"
                  className="size-full"
                >
                  <Bars
                    model={model}
                    min={axis.min}
                    max={axis.max}
                    ticks={axis.ticks}
                    plotWidth={plotWidth}
                    hovered={hover?.index ?? null}
                  />
                </svg>
                {hover && options.tooltip !== "hidden" ? (
                  <Tooltip
                    model={model}
                    hover={hover}
                    plotWidth={plotWidth}
                    format={format}
                    options={options}
                  />
                ) : null}
              </div>
              {atEnd ? yLabels : null}
            </div>
            <XLabels
              labels={edgeLabels}
              plotWidth={plotWidth}
              offset={leftWidth}
            />
          </div>
          {legend.node}
        </>
      ) : null}
    </div>
  )
}

export default HistogramPanel
