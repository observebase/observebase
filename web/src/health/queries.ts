import {
  queryOptions,
  useMutation,
  useQueryClient,
} from "@tanstack/react-query"

import { api } from "@/api/client"
import { unwrap } from "@/api/errors"
import { healthKeys } from "@/api/keys"

import { pollHealth, type HealthItem, type RunRequest } from "./health-labels"

const pollMs = 5000

export function dashboardsHealthQuery(ids: readonly string[]) {
  return queryOptions({
    queryKey: healthKeys.dashboards(ids),
    queryFn: ({ signal }) =>
      api
        .GET("/dashboard-health", {
          params: { query: { dashboard_id: [...ids], limit: ids.length } },
          signal,
        })
        .then(unwrap),
    select: (list): ReadonlyMap<string, HealthItem> =>
      new Map(list.dashboards.map((item) => [item.id, item])),
    enabled: ids.length > 0,
    refetchInterval: (query) =>
      pollHealth(
        query.state.data?.job,
        query.state.data?.dashboards ?? [],
        null,
        Date.now()
      )
        ? pollMs
        : false,
  })
}

export function healthSummaryQuery(
  folderId: string | null,
  run: RunRequest | null = null
) {
  return queryOptions({
    queryKey: healthKeys.summary(folderId),
    queryFn: ({ signal }) =>
      api
        .GET("/dashboard-health", {
          params: {
            query: {
              limit: 1,
              ...(folderId === null ? {} : { folder_id: folderId }),
            },
          },
          signal,
        })
        .then(unwrap),
    select: (list) => ({ summary: list.summary, job: list.job }),
    refetchInterval: (query) =>
      pollHealth(
        query.state.data?.job,
        query.state.data?.dashboards ?? [],
        run,
        Date.now()
      )
        ? pollMs
        : false,
  })
}

export function useRequestHealthRepair() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (dashboardId: string) =>
      api
        .POST("/dashboard-health/repairs", {
          body: { dashboard_ids: [dashboardId] },
        })
        .then(unwrap),
    onSuccess: () =>
      queryClient.invalidateQueries({ queryKey: healthKeys.all }),
  })
}

export function useRunHealth() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: () => api.POST("/dashboard-health/run").then(unwrap),
    onSuccess: () =>
      queryClient.invalidateQueries({ queryKey: healthKeys.all }),
  })
}
