import { useMemo } from "react"
import {
  queryOptions,
  useMutation,
  useInfiniteQuery,
  useQueries,
  useQuery,
  useQueryClient,
  type UseQueryResult,
} from "@tanstack/react-query"

import { api } from "@/api/client"
import { ApiError, unwrap } from "@/api/errors"
import { answerKeys, chatKeys, dashboardKeys } from "@/api/keys"
import type { components } from "@/api/schema.gen"
import { panelRequestLimiter } from "@/dashboards/limiter"
import { asDashboardSpec } from "@/dashboards/queries"
import { panelRetry } from "@/dashboards/use-panel-data"
import { noCursor } from "@/lib/paging"
import type { Panel } from "@/spec"

export type Answer = components["schemas"]["Finding"]

const activityPage = 50

export function answerQuery(id: string) {
  return queryOptions({
    queryKey: answerKeys.one(id),
    queryFn: ({ signal }) =>
      api
        .GET("/runs/{id}/answer", { params: { path: { id } }, signal })
        .then(unwrap),
    staleTime: 60_000,
  })
}

function useSavedAnswerRows(dashboardId: string) {
  return useInfiniteQuery({
    queryKey: answerKeys.savedOnDashboard(dashboardId),
    initialPageParam: noCursor,
    queryFn: ({ pageParam, signal }) =>
      api
        .GET("/activity", {
          params: {
            query: {
              dashboard_id: dashboardId,
              type: ["finding.created"],
              limit: activityPage,
              ...(pageParam === undefined ? {} : { cursor: pageParam }),
            },
          },
          signal,
        })
        .then(unwrap),
    getNextPageParam: (last) => last.next_cursor ?? undefined,
    staleTime: 10_000,
  })
}

type SavedActivity = components["schemas"]["ActivityEvent"]

function answerIdsOf(event: SavedActivity): string[] {
  const run = event.data["agent_request_id"]
  const ids = typeof run === "string" && run !== "" ? [run] : []
  return ids.includes(event.target.id) ? ids : [...ids, event.target.id]
}

function savedAnswerQuery(event: SavedActivity) {
  const [first = event.target.id, ...rest] = answerIdsOf(event)
  const read = (id: string, signal: AbortSignal) =>
    api
      .GET("/runs/{id}/answer", { params: { path: { id } }, signal })
      .then(unwrap)
  return queryOptions({
    queryKey: answerKeys.one(first),
    queryFn: async ({ signal }) => {
      try {
        return await read(first, signal)
      } catch (error) {
        const [fallback] = rest
        const gone = error instanceof ApiError && error.status === 404
        if (!gone || fallback === undefined) throw error
        return read(fallback, signal)
      }
    },
    retry: false,
    staleTime: 60_000,
  })
}

function shownAnswers(
  results: readonly UseQueryResult<{ finding: Answer }>[]
): Answer[] {
  return results.flatMap((result) =>
    result.data === undefined ? [] : [result.data.finding]
  )
}

function oldestOf(times: readonly string[]): string | null {
  return times.reduce<string | null>(
    (oldest, time) =>
      oldest === null || Date.parse(time) < Date.parse(oldest) ? time : oldest,
    null
  )
}

export function useDashboardAnswers(dashboardId: string) {
  const rows = useSavedAnswerRows(dashboardId)
  const events = useMemo(
    () => rows.data?.pages.flatMap((page) => page.activity),
    [rows.data]
  )
  const answers = useQueries({
    queries: (events ?? []).map(savedAnswerQuery),
    combine: shownAnswers,
  })
  const loadedThrough = rows.hasNextPage
    ? oldestOf([
        ...(events ?? []).map((event) => event.created_at),
        ...answers.map((answer) => answer.created_at),
      ])
    : null
  return {
    answers: events === undefined ? undefined : answers,
    loadedThrough,
    older: {
      available: rows.hasNextPage,
      fetching: rows.isFetchingNextPage,
      error: rows.isFetchNextPageError ? rows.error.message : null,
      onLoad: () => void rows.fetchNextPage(),
    },
  }
}

export function evidencePanels(finding: Answer): Panel[] {
  if (finding.evidence.length === 0) return []
  return asDashboardSpec({
    specVersion: "0",
    title: finding.title,
    time: { from: finding.from, to: finding.to },
    panels: finding.evidence,
  }).panels
}

export function useAnswerPanelData({
  answerId,
  panel,
  from,
  to,
  maxDataPoints,
  enabled,
}: {
  answerId: string
  panel: Panel
  from?: string
  to?: string
  maxDataPoints?: number | undefined
  enabled: boolean
}) {
  return useQuery({
    queryKey: answerKeys.panelData(answerId, panel.id, {
      ...(from === undefined ? {} : { from }),
      ...(to === undefined ? {} : { to }),
      ...(maxDataPoints === undefined ? {} : { maxDataPoints }),
    }),
    queryFn: ({ signal }) => {
      const query: { from?: string; to?: string; max_data_points?: number } = {}
      if (from !== undefined) query.from = from
      if (to !== undefined) query.to = to
      if (maxDataPoints !== undefined) query.max_data_points = maxDataPoints
      return panelRequestLimiter.run(
        () =>
          api
            .GET("/runs/{id}/answer/panels/{panel_id}/data", {
              params: {
                path: { id: answerId, panel_id: panel.id },
                query,
              },
              signal,
            })
            .then(unwrap),
        signal
      )
    },
    enabled,
    retry: panelRetry,
    staleTime: 0,
  })
}

export function useMakeDashboard(id: string) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: () =>
      api
        .POST("/runs/{id}/answer/dashboard", { params: { path: { id } } })
        .then(unwrap),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: dashboardKeys.list() })
      void queryClient.invalidateQueries({ queryKey: dashboardKeys.titles() })
      void queryClient.invalidateQueries({ queryKey: chatKeys.lists() })
      void queryClient.invalidateQueries({ queryKey: chatKeys.details() })
    },
  })
}
