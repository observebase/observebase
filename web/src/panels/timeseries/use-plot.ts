import { useLayoutEffect, useMemo, useRef, type RefObject } from "react"
import uPlot from "uplot"

import type { PlotPlace } from "@/annotations/markers-plugin"
import { stableJson } from "@/lib/json"
import { useTheme } from "@/lib/theme"
import type { DataPanel } from "@/spec"

import type { FieldConfig } from "../field-config"
import type { CursorMember, SharedCursor } from "../shared-cursor"
import { peerCursorAt, type PlotState, type XAxis } from "./plot-model"
import { settingsOf } from "./series-config"

import type { Model } from "./chart-model"
import { createPlot, bandOptions, type Latest } from "./create-plot"
import type { PlotAnchors } from "./use-plot-anchors"

export function usePlotLookKey(
  panel: DataPanel,
  display: Record<string, unknown>,
  configs: FieldConfig[],
  { series, ghostCount, painted }: Model
): string {
  const displayKey = useMemo(() => stableJson(display), [display])
  const configsKey = useMemo(() => stableJson(configs), [configs])
  const thresholdsKey = useMemo(
    () => stableJson(panel.thresholds ?? null),
    [panel.thresholds]
  )
  const panelAxisKey = useMemo(() => stableJson(settingsOf(panel)), [panel])

  const names = series
    .map((entry) => `${entry.key}\u0001${entry.label}`)
    .join("\u0000")
  return [
    names,
    configsKey,
    displayKey,
    ghostCount,
    panelAxisKey,
    panel.thresholdMode,
    panel.thresholdsStyle,
    thresholdsKey,
    painted,
  ].join("\u0002")
}

export function usePlot(
  hostRef: RefObject<HTMLDivElement | null>,
  containerRef: RefObject<HTMLDivElement | null>,
  latest: RefObject<Latest>,
  {
    drawn: {
      model: { series, ghostCount },
      state,
      exemplars: exemplarLayer,
      annotations,
      width: chartWidth,
      chartHeight,
    },
    ready,
    lookKey,
    cursor,
    xAxis,
    zone,
    draw,
    onPlace,
    anchors: { onDrawn, publish },
  }: {
    drawn: Latest
    ready: boolean
    lookKey: string
    cursor: SharedCursor
    xAxis: XAxis
    zone: string | undefined
    draw: uPlot.Plugin | undefined
    onPlace: (place: PlotPlace | null) => void
    anchors: PlotAnchors
  }
) {
  const { resolved: theme } = useTheme()
  const plotRef = useRef<uPlot | null>(null)
  const appliedRef = useRef<PlotState | null>(null)

  useLayoutEffect(() => {
    const container = containerRef.current
    const host = hostRef.current
    if (!container || !host || !ready) return
    const member: { current: CursorMember | null } = { current: null }
    const peerTooltip = { current: false }
    const plot = createPlot(container, {
      member,
      peerTooltip,
      host,
      latest,
      xAxis,
      zone,
      draw,
      onPlace,
      onDrawn,
    })
    if (xAxis.kind === "time") {
      member.current = cursor.join((peer) => {
        const width = plot.bbox.width / uPlot.pxRatio
        const height = plot.bbox.height / uPlot.pxRatio
        const position = peerCursorAt(
          peer ? plot.valToPos(peer.x / 1000, "x") : null,
          width,
          height
        )
        peerTooltip.current =
          peer !== null && peer.tooltip && position.left >= 0
        plot.setCursor(position)
      })
    }
    plotRef.current = plot
    appliedRef.current = latest.current.state
    return () => {
      member.current?.leave()
      plot.destroy()
      plotRef.current = null
      appliedRef.current = null
      if (onDrawn !== undefined) publish(null)
    }
  }, [
    ready,
    lookKey,
    theme,
    cursor,
    xAxis,
    zone,
    draw,
    onPlace,
    onDrawn,
    publish,
    hostRef,
    containerRef,
    latest,
  ])

  useLayoutEffect(() => {
    const plot = plotRef.current
    if (!plot || appliedRef.current === state) return
    const first = 1 + ghostCount
    plot.batch(() => {
      series.forEach((entry, index) => {
        const show = !state.hidden.has(entry.key)
        if (plot.series[first + index]?.show !== show) {
          plot.setSeries(first + index, { show })
        }
      })
      plot.delBand(null)
      state.bands.forEach((band) => plot.addBand(bandOptions(band)))
      plot.setData(state.data)
    })
    appliedRef.current = state
  }, [state, series, ghostCount])

  useLayoutEffect(() => {
    plotRef.current?.redraw(false)
  }, [exemplarLayer])

  useLayoutEffect(() => {
    plotRef.current?.redraw(false)
  }, [annotations])

  useLayoutEffect(() => {
    const plot = plotRef.current
    if (!plot || !ready) return
    if (plot.width !== chartWidth || plot.height !== chartHeight) {
      plot.setSize({ width: chartWidth, height: chartHeight })
    }
  }, [ready, chartWidth, chartHeight])
}
