import uPlot from "uplot"

import { annotateGesture, type AnnotateRange } from "@/annotations/gesture"
import {
  annotationMarkersPlugin,
  type PlotPlace,
} from "@/annotations/markers-plugin"
import type { Annotation } from "@/annotations/queries"
import type { PanelDataMeta } from "@/dashboards/queries"
import { zonedDateTime } from "@/lib/time"
import { axisFormat } from "@/lib/units"

import { readChartColors, resolveColor } from "../colors"
import { thresholdColor } from "../thresholds"
import type { CursorMember } from "../shared-cursor"
import type { PanelRendererProps } from "../types"
import { type ChartSeries, type PlotState, type XAxis } from "./plot-model"
import {
  cursorPlugin,
  exemplarsPlugin,
  thresholdsPlugin,
  thresholdStroke,
  tooltipPlugin,
  valueLabelsPlugin,
  type ExemplarLayer,
  type TooltipSeries,
} from "./plugins"
import { scaleDistribution } from "./axis-scale"
import { zonedPlotDate } from "./plot-zone"
import { isolatedPoints, squarePoints } from "./points"
import { thresholdParts } from "./threshold-style"
import { minTickSpace, timeLabels, timeTickSpace } from "./time-axis"
import {
  autoPointSize,
  axisRange,
  fillPercent,
  fillStyle,
  scaleOf,
  type AxisKey,
  type AxisSettings,
  type Interpolation,
} from "./series-config"

import type { Model } from "./chart-model"

const minSelectWidth = 5
const axisFontSize = 12
const axisLabelSize = 18
const xAxisGap = 10
const xAxisSize = 34
const noSelect = { left: 0, top: 0, width: 0, height: 0 }
const ghostDash = [2, 3]

export type Latest = {
  model: Model
  state: PlotState
  entries: TooltipSeries[]
  exemplars: ExemplarLayer
  meta: PanelDataMeta
  width: number
  chartHeight: number
  onTimeRangeSelect: PanelRendererProps["onTimeRangeSelect"]
  annotations: readonly Annotation[]
  annotate: ((range: AnnotateRange) => void) | undefined
}

type PlotConfig = {
  member: { current: CursorMember | null }
  peerTooltip: { current: boolean }
  host: HTMLElement
  latest: { current: Latest }
  xAxis: XAxis
  zone: string | undefined
  draw?: uPlot.Plugin | undefined
  onPlace: (place: PlotPlace | null) => void
  onDrawn?: ((u: uPlot) => void) | undefined
}

const tickEdgeGap = 24

const barAlign = { before: -1, center: 0, after: 1 } as const

function builder<T>(factory: T | undefined, name: string): T {
  if (factory === undefined) throw new Error(`uPlot has no ${name} paths`)
  return factory
}

const barsPaths = builder(uPlot.paths.bars, "bars")

const pathBuilders: Record<Interpolation, uPlot.Series.PathBuilder> = {
  linear: builder(uPlot.paths.linear, "linear")(),
  smooth: builder(uPlot.paths.spline, "spline")(),
  stepBefore: builder(uPlot.paths.stepped, "stepped")({ align: -1 }),
  stepAfter: builder(uPlot.paths.stepped, "stepped")({ align: 1 }),
}

const dropEdgeTicks: uPlot.Axis.Filter = (u, splits) =>
  splits.map((seconds) => {
    const x = u.valToPos(seconds, "x")
    return x < tickEdgeGap || x > u.bbox.width / uPlot.pxRatio - tickEdgeGap
      ? null
      : seconds
  })

function pointShapePaths(entry: ChartSeries): {
  paths?: uPlot.Series.Points.PathBuilder
} {
  return entry.pointShape === "square" ? { paths: squarePoints } : {}
}

function linePoints(entry: ChartSeries): uPlot.Series.Points {
  if (entry.points === "never") return { show: false }
  const color = resolveColor(entry.pointColor)
  if (entry.points === "always") {
    return {
      show: true,
      size: entry.pointSize,
      width: 0,
      fill: color,
      stroke: color,
      ...pointShapePaths(entry),
    }
  }
  return {
    show: false,
    filter: isolatedPoints,
    size: autoPointSize(entry.pointSize),
    fill: color,
    stroke: color,
    ...pointShapePaths(entry),
  }
}

function seriesOptions(
  entry: ChartSeries,
  hidden: ReadonlySet<string>,
  customPainted: boolean,
  lineStroke?: uPlot.Series.Stroke
): uPlot.Series {
  const stroke = resolveColor(entry.lineColor)
  const fillColor = resolveColor(entry.fillColor)
  const pointColor = resolveColor(entry.pointColor)
  const fill = fillPercent(entry.style, entry.fill)
  const base = {
    label: entry.label,
    scale: scaleOf[entry.axis],
    show: !hidden.has(entry.key),
    stroke,
    ...(entry.dash === undefined ? {} : { dash: entry.dash }),
    spanGaps: entry.spanNulls === true,
  }
  if (customPainted) {
    return { ...base, width: 0, paths: () => null, points: { show: false } }
  }
  if (entry.style === "bars") {
    return {
      ...base,
      width: 1,
      fill: fillStyle(fillColor, fill),
      paths: barsPaths({
        size: [entry.config.barWidthFactor, entry.config.barMaxWidth],
        align: barAlign[entry.config.barAlignment],
      }),
      points: { show: false },
    }
  }
  if (entry.style === "points") {
    return {
      ...base,
      width: 2,
      paths: () => null,
      points: {
        show: true,
        size: entry.pointSize,
        width: 0,
        fill: pointColor,
        stroke: pointColor,
        ...pointShapePaths(entry),
      },
    }
  }
  return {
    ...base,
    width: entry.lineWidth,
    ...(lineStroke ? { stroke: lineStroke } : {}),
    paths: pathBuilders[entry.interpolation],
    ...(fill > 0 ? { fill: fillStyle(fillColor, fill) } : {}),
    points: linePoints(entry),
  }
}

export function bandOptions({
  fill,
  ...band
}: PlotState["bands"][number]): uPlot.Band {
  return fill
    ? { ...band, fill: fillStyle(resolveColor(fill.color), fill.percent) }
    : band
}

function thresholdLineStroke(
  model: Model,
  entry: ChartSeries
): uPlot.Series.Stroke | undefined {
  const { thresholds } = model
  if (
    !thresholds ||
    !thresholdParts(thresholds.style).series ||
    entry.axis !== "left" ||
    entry.style !== "line"
  ) {
    return undefined
  }
  return thresholdStroke(
    thresholds.list,
    thresholds.mode,
    (color) => resolveColor(thresholdColor(color)),
    resolveColor(entry.lineColor)
  )
}

export function createPlot(container: HTMLElement, config: PlotConfig): uPlot {
  const {
    member,
    peerTooltip,
    host,
    latest,
    xAxis,
    zone,
    draw,
    onPlace,
    onDrawn,
  } = config
  const timed = xAxis.kind === "time"
  const customPainted = draw !== undefined
  const { model } = latest.current
  const { series, axes, panelAxis, ghostCount } = model
  const { state, width, chartHeight } = latest.current
  const first = 1 + ghostCount
  const colors = readChartColors()
  const font = `${axisFontSize}px ${colors.font}`
  const ghostColor = resolveColor("var(--ghost)")
  const borderColor = resolveColor("var(--chart-axis)")
  const leftSettings = axes.left ?? panelAxis

  const plugins: uPlot.Plugin[] = []
  if (model.tooltip !== "hidden") {
    plugins.push(
      tooltipPlugin(
        host,
        model.tooltip,
        model.tooltipView,
        first,
        () => latest.current.entries,
        (x) =>
          xAxis.kind === "time"
            ? zonedDateTime(x * 1000, zone)
            : xAxis.format(x),
        () => peerTooltip.current,
        () => latest.current.exemplars
      )
    )
  }
  if (model.thresholds) {
    plugins.push(
      thresholdsPlugin(
        model.thresholds.list,
        model.thresholds.mode,
        model.thresholds.style,
        (color) => resolveColor(thresholdColor(color))
      )
    )
  }
  if (onDrawn !== undefined) plugins.push({ hooks: { draw: [onDrawn] } })
  const gesture = annotateGesture(() => latest.current.annotate)
  if (timed) {
    plugins.push(
      annotationMarkersPlugin(() => latest.current.annotations, onPlace),
      gesture
    )
  }
  if (timed && !customPainted) {
    plugins.push(
      exemplarsPlugin(
        first,
        () => latest.current.exemplars,
        () => latest.current.entries
      )
    )
  }
  if (series.some((entry) => entry.config.showValues)) {
    plugins.push(
      valueLabelsPlugin(
        first,
        () => latest.current.entries,
        () => latest.current.model.painted
      )
    )
  }
  if (draw) plugins.push(draw)
  if (timed) plugins.push(cursorPlugin(member))

  const valueAxis = (
    key: AxisKey,
    side: 1 | 3,
    settings: AxisSettings,
    defaultGrid: boolean,
    show: boolean
  ): uPlot.Axis => {
    const onAxis = series.find((entry) => entry.axis === key)
    const stroke =
      settings.color === "series" && onAxis
        ? resolveColor(onAxis.color)
        : colors.muted
    return {
      scale: scaleOf[key],
      // eslint-disable-next-line @typescript-eslint/no-unsafe-enum-assignment -- uPlot declares Side as an ambient const enum, which isolatedModules cannot reference
      side,
      show,
      stroke,
      font,
      ...(settings.label
        ? {
            label: settings.label,
            labelSize: axisLabelSize,
            labelFont: font,
          }
        : {}),
      grid: {
        show: settings.grid ?? defaultGrid,
        stroke: colors.grid,
        width: 1,
      },
      ...(settings.border
        ? { border: { show: true, stroke: borderColor, width: 1 } }
        : {}),
      ticks: { show: false },
      values: (_u, splits) => {
        return splits.map(axisFormat(splits, settings.unit, settings.decimals))
      },
      size:
        settings.width ??
        ((u, values: string[] | null) => {
          if (!values) return 48
          u.ctx.font = `${axisFontSize * uPlot.pxRatio}px ${colors.font}`
          const widest = Math.max(
            ...values.map((text) => u.ctx.measureText(text).width)
          )
          return Math.ceil(widest / uPlot.pxRatio) + 14
        }),
    }
  }

  const valueScale = (settings: AxisSettings): uPlot.Scale => ({
    // eslint-disable-next-line @typescript-eslint/no-unsafe-enum-assignment -- uPlot declares Distr as an ambient const enum, which isolatedModules cannot reference
    ...(settings.percent
      ? {}
      : scaleDistribution(
          settings.scale,
          settings.logBase,
          settings.linearThreshold
        )),
    range: (_u, min, max) => axisRange(settings, min, max),
  })

  const leftShown = axes.left !== undefined || axes.right === undefined
  const options: uPlot.Options = {
    width,
    height: chartHeight,
    ...zonedPlotDate(zone),
    padding: [8, 12, 0, 0],
    legend: { show: false },
    scales: {
      x: {
        time: timed,
        range: (_u, dataMin, dataMax) => {
          const { meta } = latest.current
          const from = Date.parse(meta.from) / 1000
          const to = Date.parse(meta.to) / 1000
          if (
            timed &&
            Number.isFinite(from) &&
            Number.isFinite(to) &&
            to > from
          ) {
            return [from, to]
          }
          return dataMin === dataMax
            ? [dataMin - 1, dataMax + 1]
            : [dataMin, dataMax]
        },
      },
      y: valueScale(leftSettings),
      ...(axes.right ? { y2: valueScale(axes.right) } : {}),
      ...(axes.hidden ? { y3: valueScale(axes.hidden) } : {}),
    },
    axes: [
      {
        show: model.xAxisShown,
        stroke: colors.muted,
        font,
        gap: xAxisGap,
        size: model.xAxisShown ? xAxisSize : 0,
        grid: { stroke: colors.grid, width: 1, filter: dropEdgeTicks },
        ticks: { show: false },
        filter: dropEdgeTicks,
        space: (_u, _axis, min, max) =>
          xAxis.kind === "time"
            ? timeTickSpace(max, max - min, zone)
            : minTickSpace,
        values: (u, splits) =>
          xAxis.kind === "time"
            ? timeLabels(
                splits,
                (u.scales.x?.max ?? 0) - (u.scales.x?.min ?? 0),
                zone
              )
            : splits.map((value: number | null) =>
                value === null ? "" : xAxis.format(value)
              ),
      },
      valueAxis("left", 3, leftSettings, leftShown, leftShown),
      ...(axes.right
        ? [valueAxis("right", 1, axes.right, !leftShown, true)]
        : []),
    ],
    series: [
      {},
      ...Array.from({ length: ghostCount }, () => ({
        label: "Saved",
        scale: "y",
        stroke: ghostColor,
        dash: ghostDash,
        width: 2,
        spanGaps: false,
        points: { show: false },
      })),
      ...series.map((entry, index) =>
        seriesOptions(
          entry,
          state.hidden,
          index < model.painted,
          thresholdLineStroke(model, entry)
        )
      ),
    ],
    bands: state.bands.map(bandOptions),
    cursor: {
      drag: { x: timed, y: false, setScale: false },
      points: {
        size: (_u, index) => (index < first + model.painted ? 0 : 6),
      },
    },
    hooks: timed
      ? {
          setSelect: [
            (u) => {
              const { left, width: selected } = u.select
              if (selected >= minSelectWidth) {
                const from = u.posToVal(left, "x") * 1000
                const to = u.posToVal(left + selected, "x") * 1000
                const range = { fromMs: Math.round(from), toMs: Math.round(to) }
                if (gesture.consumeSelect()) latest.current.annotate?.(range)
                else latest.current.onTimeRangeSelect(range.fromMs, range.toMs)
              }
              u.setSelect(noSelect, false)
            },
          ],
        }
      : {},
    plugins,
  }

  return new uPlot(options, state.data, container)
}
