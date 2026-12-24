import {
  queryOptions,
  useMutation,
  useQueryClient,
} from "@tanstack/react-query"

import { api } from "@/api/client"
import { unwrap } from "@/api/errors"
import { repairKeys } from "@/api/keys"
import type { components } from "@/api/schema.gen"

import { anyActive } from "./repair-state"

export type RepairsQueued = components["schemas"]["RepairsQueued"]
type RepairTarget =
  { dashboardId: string } | { all: true; folderId: string | null }

const pollMs = 5000

export function repairsQuery(
  folderId: string | null,
  page: number,
  pageSize: number
) {
  return queryOptions({
    queryKey: repairKeys.list(folderId, page, pageSize),
    queryFn: ({ signal }) =>
      api
        .GET("/repairs", {
          params: {
            query: {
              limit: pageSize,
              offset: (page - 1) * pageSize,
              ...(folderId === null ? {} : { folder_id: folderId }),
            },
          },
          signal,
        })
        .then(unwrap),
    placeholderData: (previous) => previous,
    refetchInterval: (query) =>
      anyActive(query.state.data?.dashboards ?? []) ? pollMs : false,
  })
}

function bodyOf(target: RepairTarget) {
  if ("dashboardId" in target) return { dashboard_ids: [target.dashboardId] }
  return {
    all: true as const,
    ...(target.folderId === null ? {} : { folder_id: target.folderId }),
  }
}

export function useRequestRepairs() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (target: RepairTarget) =>
      api.POST("/repairs", { body: bodyOf(target) }).then(unwrap),
    onSuccess: () =>
      queryClient.invalidateQueries({ queryKey: repairKeys.all }),
  })
}
