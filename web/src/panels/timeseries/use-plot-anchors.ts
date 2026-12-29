import { useLayoutEffect, useMemo, useRef, type RefObject } from "react"
import uPlot from "uplot"

import type { AlignedFrames } from "./align"
import type { ChartSeries } from "./plot-model"
import { plotXs } from "./plot-data"
import type { TooltipSeries } from "./plugins"
import { rectWithin, surfaceOf, useAnchorPublisher } from "../anchor-layout"
import { seriesLabels } from "../anchors"
import type { AnchorSeries, TimeseriesAnchorLayout } from "./anchors"
import { formatTogether } from "./series-config"

import type { Latest } from "./create-plot"

export function usePlotAnchors(
  latest: RefObject<Latest>,
  aligned: AlignedFrames,
  { drawn, width, height }: { drawn: boolean; width: number; height: number }
) {
  const publish = useAnchorPublisher("timeseries")
  const frameLabels = useMemo(
    () => new Map(aligned.series.map(({ key, frame }) => [key, frame.labels])),
    [aligned.series]
  )
  const anchorInput = useRef({ frameLabels, width, height })
  useLayoutEffect(() => {
    anchorInput.current = { frameLabels, width, height }
  })
  const onDrawn = useMemo(
    () =>
      drawn
        ? (u: uPlot) => {
            const { frameLabels, width, height } = anchorInput.current
            publish(
              timeseriesAnchorLayout(u, {
                body: { width, height },
                first: 1 + latest.current.model.ghostCount,
                series: latest.current.model.series,
                entries: latest.current.entries,
                frameLabels,
              })
            )
          }
        : undefined,
    [drawn, publish, latest]
  )
  return { onDrawn, publish }
}

export type PlotAnchors = ReturnType<typeof usePlotAnchors>

function timeseriesAnchorLayout(
  u: uPlot,
  {
    body,
    first,
    series,
    entries,
    frameLabels,
  }: {
    body: { width: number; height: number }
    first: number
    series: readonly ChartSeries[]
    entries: readonly TooltipSeries[]
    frameLabels: ReadonlyMap<string, Record<string, string> | undefined>
  }
): TimeseriesAnchorLayout {
  const plot = rectWithin(u.over, surfaceOf(u.over))
  const xs = plotXs(u)
  const hidden: Record<string, string>[] = []
  const drawn: AnchorSeries[] = series.flatMap((entry, index) => {
    const options = u.series[first + index]
    const data = u.data[first + index]
    const tooltip = entries[index]
    if (options?.show !== true && tooltip) {
      hidden.push(seriesLabels(frameLabels.get(entry.key), tooltip.label))
    }
    if (options?.show !== true || data === undefined || !tooltip) return []
    const scale = options.scale ?? "y"
    return [
      {
        name: tooltip.label,
        labels: frameLabels.get(entry.key) ?? {},
        ys: Array.from(data, (value) =>
          value === null || value === undefined
            ? null
            : u.valToPos(value, scale)
        ),
        values: entry.values.map((value) => value ?? null),
        format: (value: number) =>
          formatTogether([{ value, config: tooltip.config }])[0] ?? "",
      },
    ]
  })
  return {
    body,
    plot,
    xMin: u.scales.x?.min ?? NaN,
    xMax: u.scales.x?.max ?? NaN,
    xs,
    series: drawn,
    hidden,
  }
}
