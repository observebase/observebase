import { useQuery } from "@tanstack/react-query"
import { useEffect, useEffectEvent } from "react"

import { api } from "@/api/client"
import { ApiError, isRetryable, unwrap } from "@/api/errors"
import type { Selections } from "@/api/keys"
import { instantPanelTypes, isDataPanel, type Panel } from "@/spec"

import { readBuild } from "@/observebase/build"

import { panelRequestLimiter } from "./limiter"
import {
  keepsPreviousData,
  panelDataInput,
  panelDataKey,
  panelFingerprint,
  type PanelSource,
} from "./panel-source"
import { withVariables } from "./search"

type Args = {
  source: PanelSource
  panel: Panel
  from?: string | undefined
  to?: string | undefined
  timezone?: string | undefined
  vars: Selections
  maxDataPoints?: number | undefined
  refreshMs: number | null
  enabled: boolean
  inView: boolean
}

export function maxDataPointsFor(
  panel: Panel,
  pixelWidth: number
): number | undefined {
  if (!isDataPanel(panel) || instantPanelTypes.includes(panel.type)) {
    return undefined
  }
  const bucketed = Math.ceil(pixelWidth / 100) * 100
  return Math.min(Math.max(bucketed, 100), 1100)
}

export function panelRetry(count: number, error: unknown): boolean {
  if (error instanceof ApiError) {
    if (error.code === "query_timeout") return false
    if (error.code === "datasource_unavailable") return count < 1
  }
  return count < 3 && isRetryable(error)
}

function missedRefresh(
  dataUpdatedAt: number,
  now: number,
  refreshMs: number | null
): boolean {
  return (
    refreshMs !== null && dataUpdatedAt > 0 && now - dataUpdatedAt >= refreshMs
  )
}

export function usePanelData({
  source,
  panel,
  from,
  to,
  timezone,
  vars,
  maxDataPoints,
  refreshMs,
  enabled,
  inView,
}: Args) {
  const input = panelDataInput({ from, to, timezone, vars, maxDataPoints })
  const { selections, tz } = input
  const fingerprint = source.kind === "build" ? panelFingerprint(panel) : ""
  const query = useQuery({
    queryKey: panelDataKey(source, panel.id, fingerprint, input),
    queryFn: ({ signal, client }) => {
      const query: {
        from?: string
        to?: string
        tz?: string
        max_data_points?: number
      } = {}
      if (from !== undefined) query.from = from
      if (to !== undefined) query.to = to
      if (tz !== undefined) query.tz = tz
      if (maxDataPoints !== undefined) query.max_data_points = maxDataPoints
      const params = withVariables(query, selections)
      const request = () => {
        switch (source.kind) {
          case "version":
            return api.GET(
              "/dashboards/{id}/versions/{version}/panels/{panel_id}/data",
              {
                params: {
                  path: {
                    id: source.dashboardId,
                    version: source.version,
                    panel_id: panel.id,
                  },
                  query: params,
                },
                signal,
              }
            )
          case "build":
            return api.GET("/runs/{id}/build/panels/{panel_id}/data", {
              params: {
                path: { id: source.requestId, panel_id: panel.id },
                query: params,
              },
              signal,
            })
          case "public":
            return api.GET("/public/{token}/panels/{panel_id}/data", {
              params: {
                path: { token: source.token, panel_id: panel.id },
                query: params,
              },
              signal,
            })
          case "block":
            return api.GET("/blocks/{id}/data", {
              params: { path: { id: source.blockId }, query: params },
              signal,
            })
          case "proposal":
            return api.GET("/proposals/{id}/panels/{panel_id}/data", {
              params: {
                path: { id: source.proposalId, panel_id: panel.id },
                query: params,
              },
              signal,
            })
        }
      }
      const read = () =>
        panelRequestLimiter.run(() => request().then(unwrap), signal)
      return source.kind === "build"
        ? readBuild(client, source.requestId, signal, read)
        : read()
    },
    enabled,
    placeholderData: (previous, previousQuery) =>
      previousQuery !== undefined &&
      keepsPreviousData(source, fingerprint, previousQuery.queryKey)
        ? previous
        : undefined,
    staleTime: 0,
    gcTime: 300_000,
    refetchInterval: inView && refreshMs !== null ? refreshMs : false,
    retry: panelRetry,
  })
  const { refetch, dataUpdatedAt } = query
  const catchUp = useEffectEvent(() => {
    if (enabled && missedRefresh(dataUpdatedAt, Date.now(), refreshMs)) {
      void refetch({ cancelRefetch: false })
    }
  })
  useEffect(() => {
    if (inView) catchUp()
  }, [inView])
  return query
}
