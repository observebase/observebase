import { useCallback, useEffect, useMemo, type RefObject } from "react"

import type { Selections } from "@/api/keys"
import { datasourceTypeOf, useDatasources } from "@/datasources/queries"
import { downloadCsv } from "@/inspect/csv"
import type { InspectTarget } from "@/inspect/inspect-pane"
import { prepareFrames, type DatasourceTypeOf } from "@/panels/transforms"
import { useGazetteers } from "@/panels/transforms/use-gazetteers"
import { panelTitle, resolveDatasourceRef } from "@/spec"

import {
  panelDataInput,
  panelDataKey,
  panelFingerprint,
  type PanelSource,
} from "./panel-source"
import type { WireFrame } from "./queries"
import type { usePanelData } from "./use-panel-data"
import type { usePreparedPanel } from "./use-prepared-panel"

type PreparedPanel = ReturnType<typeof usePreparedPanel>
type PanelQueryResult = ReturnType<typeof usePanelData>

export function useFramePreparer(
  { dataPanel: panel, reusedFilter }: PreparedPanel,
  vars: Selections
) {
  const datasources = useDatasources()
  const gazetteers = useGazetteers(panel?.transform)
  return useCallback(
    (frames: WireFrame[]) => {
      if (!panel) return []
      const typeOf: DatasourceTypeOf = (ref) => {
        const uid = resolveDatasourceRef(ref, vars)
        return uid === undefined
          ? undefined
          : datasourceTypeOf(datasources.data, uid)
      }
      return prepareFrames(
        panel,
        frames,
        typeOf,
        reusedFilter,
        vars,
        gazetteers
      )
    },
    [panel, vars, reusedFilter, datasources.data, gazetteers]
  )
}

type FramePreparer = ReturnType<typeof useFramePreparer>

type Request = {
  source: PanelSource
  from: string | undefined
  to: string | undefined
  timezone: string | undefined
  selections: Selections
  maxDataPoints: number | undefined
}

function useInspectKey(
  inspected: boolean,
  { panel, dataPanel }: PreparedPanel,
  { source, from, to, timezone, selections, maxDataPoints }: Request
) {
  const requested = dataPanel ?? panel
  return useMemo(
    () =>
      inspected
        ? panelDataKey(
            source,
            requested.id,
            source.kind === "build" ? panelFingerprint(requested) : "",
            panelDataInput({
              from,
              to,
              timezone,
              vars: selections,
              maxDataPoints,
            })
          )
        : undefined,
    [
      inspected,
      source,
      requested,
      from,
      to,
      timezone,
      selections,
      maxDataPoints,
    ]
  )
}

export function usePublishedInspection({
  inspected,
  onInspectTarget,
  prepared,
  request,
  query,
  prepare,
  bodyRef,
}: {
  inspected: boolean
  onInspectTarget: ((target: InspectTarget | null) => void) | undefined
  prepared: PreparedPanel
  request: Request
  query: PanelQueryResult
  prepare: FramePreparer
  bodyRef: RefObject<HTMLDivElement | null>
}) {
  const { panel, dataPanel } = prepared
  const { selections } = request
  const { data, refetch } = query
  const queryKey = useInspectKey(inspected, prepared, request)
  const frames = useMemo(
    () => (inspected && data ? prepare(data.frames) : undefined),
    [inspected, data, prepare]
  )
  const title = panelTitle(panel)
  useEffect(() => {
    if (!dataPanel || !onInspectTarget || queryKey === undefined) return
    onInspectTarget({
      panel: dataPanel,
      title,
      data,
      frames,
      queryKey,
      selections,
      body: bodyRef,
      refetch: () => void refetch(),
    })
  }, [
    dataPanel,
    onInspectTarget,
    title,
    data,
    queryKey,
    frames,
    selections,
    refetch,
    bodyRef,
  ])
  useEffect(() => {
    if (!inspected || !onInspectTarget) return
    return () => onInspectTarget(null)
  }, [inspected, onInspectTarget])
}

export function useCsvDownload(
  { panel, dataPanel }: PreparedPanel,
  { data }: PanelQueryResult,
  prepare: FramePreparer
): (() => void) | undefined {
  const title = panelTitle(panel)
  return useMemo(
    () =>
      dataPanel === undefined
        ? undefined
        : () => {
            if (data) downloadCsv(prepare(data.frames), title)
          },
    [dataPanel, data, prepare, title]
  )
}
