import { useCallback, useLayoutEffect, useMemo } from "react"

import type { DataPanel } from "@/spec"

import type { FieldConfig } from "../field-config"
import { displayLabels } from "../transforms/series-names"
import type { AlignedFrames } from "./align"
import { chartSeries, configuredKeys } from "./plot-model"
import { emptySeriesState, useSeriesStore } from "./series-state"

export function useChartSeries(
  panel: DataPanel,
  stateScope: string,
  aligned: AlignedFrames,
  configs: FieldConfig[]
) {
  const stateKey = `${stateScope}:${panel.id}`
  const stored = useSeriesStore((store) => store.panels[stateKey])
  const commitKeys = useSeriesStore((store) => store.commit)
  const toggleKey = useSeriesStore((store) => store.toggle)
  const { slots, hidden: storedHidden } = stored ?? emptySeriesState

  const keys = useMemo(
    () => configuredKeys(aligned.series, configs),
    [aligned.series, configs]
  )
  const series = useMemo(
    () => chartSeries(aligned.series, configs, slots),
    [aligned.series, configs, slots]
  )
  const shownLabels = useMemo(() => {
    const labels = displayLabels(
      panel,
      aligned.series.map(({ frame, field, label }) => ({
        frame,
        field,
        name: label,
      }))
    )
    return new Map(aligned.series.map(({ key }, index) => [key, labels[index]]))
  }, [panel, aligned.series])
  const shownLabel = useCallback(
    (entry: { key: string; label: string }) =>
      shownLabels.get(entry.key) ?? entry.label,
    [shownLabels]
  )

  const toggle = useCallback(
    (key: string) => toggleKey(stateKey, key),
    [toggleKey, stateKey]
  )

  useLayoutEffect(() => {
    commitKeys(stateKey, keys)
  }, [commitKeys, stateKey, keys])

  return { series, keys, storedHidden, toggle, shownLabel }
}

export type ShownLabel = ReturnType<typeof useChartSeries>["shownLabel"]
