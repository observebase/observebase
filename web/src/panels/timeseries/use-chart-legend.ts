import { useLayoutEffect, useMemo, useRef, useState } from "react"

import { reducerLabel } from "../reducers"
import { rootFontSize } from "../legend/legend"
import {
  effectiveLegendMode,
  legendOrder,
  legendWorthShowing,
} from "../legend/legend-model"
import { useLegendTextMeasure } from "../legend/legend-measure"
import { legendTableWidth, rightLegendWidth } from "../legend/legend-width"
import { legendCells } from "./plot-model"
import type { TimeseriesDisplay } from "./series-config"
import { visibleSeries } from "./series-state"

import { useChartSeries } from "./use-chart-series"

export function useChartLegend(
  {
    series,
    keys,
    storedHidden,
    shownLabel,
  }: Omit<ReturnType<typeof useChartSeries>, "toggle">,
  options: TimeseriesDisplay,
  width: number
) {
  const ref = useRef<HTMLDivElement>(null)
  const [measuredHeight, setMeasuredHeight] = useState(0)
  const reducers = options.legendValues
  const mode = effectiveLegendMode(options.legendMode, reducers)
  const order = useMemo(
    () =>
      legendOrder(
        series.map((entry) => ({
          key: entry.key,
          label: shownLabel(entry),
          values: entry.fieldValues,
          hidden: entry.config.hideInLegend,
        })),
        {
          mode,
          values: reducers,
          ...(options.legendSortBy === undefined
            ? {}
            : { sortBy: options.legendSortBy }),
          sortDesc: options.legendSortDesc,
          hideZero: options.legendHideZero,
          hideEmpty: options.legendHideEmpty,
        }
      ),
    [series, shownLabel, mode, reducers, options]
  )
  const listed = useMemo(
    () =>
      order.flatMap((index) => {
        const entry = series[index]
        return entry === undefined ? [] : [entry]
      }),
    [order, series]
  )
  const shown =
    legendWorthShowing(series.length, reducers) &&
    options.legend !== "hidden" &&
    order.length > 0
  const placement = options.legend === "right" ? "right" : "bottom"
  const hidden = useMemo(
    () => visibleSeries(storedHidden, keys, shown),
    [storedHidden, keys, shown]
  )
  const cells = useMemo(() => legendCells(listed, reducers), [listed, reducers])
  const rightLegend = shown && placement === "right"
  const textMeasure = useLegendTextMeasure()
  const tableWidth = useMemo(() => {
    if (!rightLegend || reducers.length === 0) return null
    const rem = rootFontSize()
    return legendTableWidth(
      listed.map(shownLabel),
      reducers.map(reducerLabel),
      cells,
      textMeasure(rem),
      rem
    )
  }, [rightLegend, listed, shownLabel, reducers, cells, textMeasure])
  const legendWidth = rightLegend
    ? rightLegendWidth(tableWidth, width, options.legendWidth)
    : 0
  const bottomLegend = shown && placement === "bottom"
  useLayoutEffect(() => {
    const element = ref.current
    if (!element || !bottomLegend) return
    const observer = new ResizeObserver(() =>
      setMeasuredHeight(Math.ceil(element.getBoundingClientRect().height))
    )
    observer.observe(element)
    return () => observer.disconnect()
  }, [bottomLegend, mode, reducers.length])

  return {
    ref,
    listed,
    cells,
    mode,
    shown,
    placement,
    hidden,
    width: legendWidth,
    height: bottomLegend ? measuredHeight : 0,
  } as const
}

export type LegendState = ReturnType<typeof useChartLegend>
