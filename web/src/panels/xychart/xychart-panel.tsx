import { useMemo, useState } from "react"

import { useElementSize } from "@/lib/use-element-size"
import { useTheme, type ResolvedTheme } from "@/lib/theme"
import { cn } from "@/lib/utils"

import { useSeriesLegend } from "../legend/use-series-legend"
import type { PanelRenderer } from "../types"
import { toPixelX, toPixelY, XyCanvas } from "./xy-canvas"
import {
  axisTicks,
  legendEntries,
  nearestPoint,
  pointSummary,
  pointsAtX,
  tooltipHits,
  xyData,
  xyModel,
  xyOptions,
  type XyAxis,
  type XyHit,
  type XyModel,
  type XyOptions,
  type XyTick,
} from "./xy-model"

const padTop = 8
const padLeft = 4
const padRight = 12
const xTickHeight = 24
const axisLabelThickness = 18
const characterWidth = 7
const minYLabelWidth = 28
const yTickSpacing = 40
const xTickSpacing = 88
const hoverRadius = 24
const tooltipOffset = 12
const markerPadding = 4
const minMarker = 12

type Hover = { x: number; y: number }

function YLabels({
  ticks,
  model,
  width,
  height,
  atEnd,
}: {
  ticks: XyTick[]
  model: XyModel
  width: number
  height: number
  atEnd: boolean
}) {
  const { label } = model.y.settings
  const tint = model.y.color ?? undefined
  return (
    <div
      aria-hidden="true"
      className="relative shrink-0 text-xs text-muted-foreground tabular-nums"
      style={{ width, height, color: tint }}
    >
      {ticks.map((tick) => (
        <span
          key={tick.value}
          className={cn(
            "absolute translate-y-[-50%] leading-4 whitespace-nowrap",
            atEnd ? "left-2" : "right-2"
          )}
          style={{ top: toPixelY(model, tick.value, height) }}
        >
          {tick.text}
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
  ticks,
  model,
  width,
  offset,
  axis,
}: {
  ticks: XyTick[]
  model: XyModel
  width: number
  offset: number
  axis: XyAxis
}) {
  const { label } = axis.settings
  return (
    <div
      aria-hidden="true"
      className="relative shrink-0 text-xs text-muted-foreground tabular-nums"
      style={{
        marginLeft: offset,
        width,
        height: xTickHeight + (label ? axisLabelThickness : 0),
        color: axis.color ?? undefined,
      }}
    >
      {ticks.map((tick) => (
        <span
          key={tick.value}
          className="absolute top-1.5 -translate-x-1/2 leading-4 whitespace-nowrap"
          style={{ left: toPixelX(model, tick.value, width) }}
        >
          {tick.text}
        </span>
      ))}
      {label ? (
        <span
          data-part="axis-label"
          className="absolute inset-x-0 text-center leading-[18px] whitespace-nowrap"
          style={{ top: xTickHeight }}
        >
          {label}
        </span>
      ) : null}
    </div>
  )
}

function Tooltip({
  model,
  hits,
  at,
  width,
  height,
  options,
}: {
  model: XyModel
  hits: XyHit[]
  at: Hover
  width: number
  height: number
  options: XyOptions
}) {
  const onRight = at.x > width / 2
  const head = hits[0]
  const first = head === undefined ? null : pointSummary(model, head)
  const headSeries = head === undefined ? undefined : model.series[head.series]
  if (first === null || headSeries === undefined) return null
  return (
    <div
      role="tooltip"
      className="pointer-events-none absolute z-10 min-w-36 overflow-hidden rounded-control border border-border bg-popover px-2 py-1.5 text-xs text-popover-foreground"
      style={{
        top: Math.min(at.y + tooltipOffset, Math.max(0, height - 64)),
        maxWidth: options.tooltipMaxWidth,
        maxHeight: options.tooltipMaxHeight,
        ...(onRight
          ? { right: width - at.x + tooltipOffset }
          : { left: at.x + tooltipOffset }),
      }}
    >
      <div className="mb-1 flex justify-between gap-3 text-muted-foreground tabular-nums">
        <span className="min-w-0 truncate">{headSeries.xName}</span>
        <span>{first.x}</span>
      </div>
      {hits.map((hit) => {
        const series = model.series[hit.series]
        const text = pointSummary(model, hit)
        const point = series?.points[hit.index]
        if (series === undefined || text === null || point === undefined) {
          return null
        }
        return (
          <div key={series.key}>
            <div className="flex items-center gap-1.5">
              <span
                aria-hidden="true"
                className="size-2 shrink-0"
                style={{ backgroundColor: point[2] }}
              />
              <span className="min-w-0 flex-1 truncate">{series.name}</span>
              <span className="font-medium tabular-nums">{text.y}</span>
            </div>
            {text.extras.map((extra) => (
              <div
                key={extra.name}
                className="flex justify-between gap-3 pl-3.5 text-muted-foreground tabular-nums"
              >
                <span className="min-w-0 truncate">{extra.name}</span>
                <span>{extra.text}</span>
              </div>
            ))}
          </div>
        )
      })}
    </div>
  )
}

function Message({ children }: { children: string }) {
  return (
    <div className="flex size-full items-center justify-center p-3 text-center text-sm text-muted-foreground">
      {children}
    </div>
  )
}

function useXyAxes(
  model: XyModel,
  size: { width: number; height: number } | null
) {
  const yHidden = model.y.settings.side === "hidden"
  const xHidden = model.x.settings.side === "hidden"
  const atEnd = model.y.settings.side === "end"

  const xAxisHeight = xHidden
    ? 0
    : xTickHeight + (model.x.settings.label ? axisLabelThickness : 0)
  const plotHeight = size ? size.height - xAxisHeight - padTop : 0
  const yTicks = useMemo(
    () =>
      axisTicks(
        model.y.range,
        model.y.config,
        Math.floor(plotHeight / yTickSpacing),
        model.y.scale
      ),
    [model.y, plotHeight]
  )
  const widest = Math.max(0, ...yTicks.map((tick) => tick.text.length))
  const autoWidth =
    Math.max(minYLabelWidth, widest * characterWidth + 12) +
    (model.y.settings.label ? axisLabelThickness : 0)
  const axisWidth = yHidden ? padLeft : (model.y.settings.width ?? autoWidth)
  const leftWidth = atEnd ? padLeft : axisWidth
  const rightWidth = (atEnd ? axisWidth : 0) + padRight
  const plotWidth = size ? size.width - leftWidth - rightWidth : 0
  const xTicks = useMemo(
    () =>
      axisTicks(
        model.x.range,
        model.x.config,
        Math.floor(plotWidth / xTickSpacing),
        model.x.scale
      ),
    [model.x, plotWidth]
  )
  return { plotWidth, plotHeight, leftWidth, axisWidth, xTicks, yTicks }
}

function hoverHits(
  model: XyModel,
  hover: Hover,
  options: XyOptions,
  plot: { width: number; height: number }
): XyHit[] {
  if (options.tooltip === "hidden") return []
  const nearest = nearestPoint(model, hover.x, hover.y, {
    ...plot,
    radius: hoverRadius,
  })
  if (!nearest) return []
  if (options.tooltip === "single")
    return tooltipHits(model, [nearest], options)
  const point = model.series[nearest.series]?.points[nearest.index]
  return tooltipHits(
    model,
    point === undefined ? [] : pointsAtX(model, point[0]),
    options
  )
}

function HitMarker({
  model,
  hit,
  width,
  height,
}: {
  model: XyModel
  hit: XyHit | undefined
  width: number
  height: number
}) {
  const point = hit && model.series[hit.series]?.points[hit.index]
  if (!point) return null
  const markerSize = Math.max(minMarker, point[3] + markerPadding)
  return (
    <span
      aria-hidden="true"
      className="pointer-events-none absolute -translate-x-1/2 -translate-y-1/2 rounded-full border-2 border-foreground"
      style={{
        width: markerSize,
        height: markerSize,
        left: toPixelX(model, point[0], width),
        top: toPixelY(model, point[1], height),
      }}
    />
  )
}

function XyPlot({
  model,
  axes: { plotWidth, plotHeight, leftWidth, axisWidth, xTicks, yTicks },
  theme,
  options,
  hover,
  hits,
  onHover,
}: {
  model: XyModel
  axes: ReturnType<typeof useXyAxes>
  theme: ResolvedTheme
  options: XyOptions
  hover: Hover | null
  hits: XyHit[]
  onHover: (hover: Hover | null) => void
}) {
  const yHidden = model.y.settings.side === "hidden"
  const atEnd = model.y.settings.side === "end"
  const yLabels = (
    <YLabels
      ticks={yTicks}
      model={model}
      width={atEnd ? axisWidth : leftWidth}
      height={plotHeight}
      atEnd={atEnd}
    />
  )

  return (
    <>
      <div className="flex">
        {atEnd || yHidden ? <div style={{ width: padLeft }} /> : yLabels}
        <div className="relative" style={{ width: plotWidth }}>
          <XyCanvas
            model={model}
            width={plotWidth}
            height={plotHeight}
            theme={theme}
            show={options.show}
            xTicks={xTicks}
            yTicks={yTicks}
            label={`XY chart with ${model.series.length} series`}
            onHover={onHover}
          />
          <HitMarker
            model={model}
            hit={hits[0]}
            width={plotWidth}
            height={plotHeight}
          />
          {hover && hits.length > 0 ? (
            <Tooltip
              model={model}
              hits={hits}
              at={hover}
              width={plotWidth}
              height={plotHeight}
              options={options}
            />
          ) : null}
        </div>
        {atEnd && !yHidden ? yLabels : null}
      </div>
      {model.x.settings.side === "hidden" ? null : (
        <XLabels
          ticks={xTicks}
          model={model}
          width={plotWidth}
          offset={leftWidth}
          axis={model.x}
        />
      )}
    </>
  )
}

const XychartPanel: PanelRenderer = ({
  panel,
  frames,
  fields,
  display,
  width,
  height,
  stateScope,
}) => {
  const { resolved: theme } = useTheme()
  const { ref: measure, size } = useElementSize<HTMLDivElement>()
  const [hover, setHover] = useState<Hover | null>(null)
  const options = useMemo(() => xyOptions(display), [display])
  const data = useMemo(
    () => xyData(frames, fields, display),
    [frames, fields, display]
  )
  const legend = useSeriesLegend({
    stateKey: `${stateScope}:${panel.id}`,
    entries: useMemo(() => legendEntries(data.series), [data.series]),
    options,
    width,
    height,
  })
  const model = useMemo(
    () => xyModel(data, legend.hidden),
    [data, legend.hidden]
  )
  const { show } = options
  const axes = useXyAxes(model, size)
  const { plotWidth, plotHeight } = axes
  const ready = size !== null && plotWidth > 0 && plotHeight > 0

  const hits = useMemo<XyHit[]>(
    () =>
      hover && ready
        ? hoverHits(model, hover, options, {
            width: plotWidth,
            height: plotHeight,
          })
        : [],
    [hover, ready, model, plotWidth, plotHeight, options]
  )
  return (
    <div
      data-series={model.series.length}
      data-show={show}
      data-legend={legend.placement ?? "hidden"}
      className={cn(
        "flex min-h-0 min-w-0",
        legend.placement === "right" ? "flex-row" : "flex-col"
      )}
      style={{ width, height }}
    >
      {data.reason ? (
        <Message>{data.reason}</Message>
      ) : (
        <>
          <div
            ref={measure}
            className="flex min-h-0 min-w-0 flex-1 flex-col"
            style={{ paddingTop: padTop }}
          >
            {ready ? (
              <XyPlot
                model={model}
                axes={axes}
                theme={theme}
                options={options}
                hover={hover}
                hits={hits}
                onHover={setHover}
              />
            ) : null}
          </div>
          {legend.node}
        </>
      )}
    </div>
  )
}

export default XychartPanel
