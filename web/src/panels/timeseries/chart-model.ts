import type { PanelDataMeta, WireFrame } from "@/dashboards/queries"
import type { DataPanel } from "@/spec"

import type { AlignedFrames } from "./align"
import {
  thresholdsFor,
  type ChartSeries,
  type ThresholdLines,
} from "./plot-model"
import { exemplarPoints } from "./exemplars"
import { type ExemplarLayer, type TooltipView } from "./plugins"
import {
  axesInUse,
  scaleOf,
  settingsOf,
  type AxesInUse,
  type AxisSettings,
  type TimeseriesDisplay,
} from "./series-config"

export const noExemplars: ExemplarLayer = { points: [], seriesKeys: [] }

export type Model = {
  series: ChartSeries[]
  axes: AxesInUse
  panelAxis: AxisSettings
  ghostCount: number
  thresholds: ThresholdLines | null
  tooltip: "single" | "all" | "hidden"
  tooltipView: TooltipView
  xAxisShown: boolean
  painted: number
}

export function modelFor(
  panel: DataPanel,
  series: ChartSeries[],
  ghostCount: number,
  options: Pick<
    TimeseriesDisplay,
    | "tooltip"
    | "tooltipSort"
    | "tooltipHideZeros"
    | "tooltipCumulative"
    | "tooltipMaxWidth"
    | "tooltipMaxHeight"
    | "xAxis"
  >,
  tightRange: boolean,
  painted: number
): Model {
  const axes = axesInUse(
    series,
    series.map(({ config }) => config),
    panel,
    ghostCount
  )
  if (tightRange && axes.left) axes.left = { ...axes.left, tight: true }
  return {
    series,
    axes,
    panelAxis: settingsOf(panel),
    ghostCount,
    thresholds: thresholdsFor(series, axes.left, panel),
    tooltip: options.tooltip,
    tooltipView: {
      sort: options.tooltipSort,
      hideZeros: options.tooltipHideZeros,
      cumulative: options.tooltipCumulative,
      maxWidth: options.tooltipMaxWidth,
      maxHeight: options.tooltipMaxHeight,
    },
    xAxisShown: options.xAxis !== "hidden",
    painted,
  }
}

function exemplarRange(
  meta: PanelDataMeta,
  xs: readonly number[]
): [number, number] {
  const from = Date.parse(meta.from) / 1000
  const to = Date.parse(meta.to) / 1000
  if (Number.isFinite(from) && Number.isFinite(to) && to > from) {
    return [from, to]
  }
  return [xs[0] ?? 0, xs[xs.length - 1] ?? 0]
}

export function exemplarLayerFor(
  frames: readonly WireFrame[],
  aligned: AlignedFrames,
  series: ChartSeries[],
  meta: PanelDataMeta
): ExemplarLayer {
  if (frames.length === 0) return noExemplars
  const alignedByKey = new Map(
    aligned.series.map((entry) => [entry.key, entry])
  )
  const matchable = series.flatMap((entry) => {
    const source = alignedByKey.get(entry.key)
    return source
      ? [
          {
            key: entry.key,
            ref: source.frame.ref,
            labels: source.frame.labels,
            scale: scaleOf[entry.axis],
          },
        ]
      : []
  })
  return {
    points: exemplarPoints(frames, matchable, exemplarRange(meta, aligned.xs)),
    seriesKeys: series.map((entry) => entry.key),
  }
}
