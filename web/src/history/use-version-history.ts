import { queryOptions, useInfiniteQuery } from "@tanstack/react-query"

import { api } from "@/api/client"
import { unwrap } from "@/api/errors"
import { dashboardKeys } from "@/api/keys"
import type { components } from "@/api/schema.gen"

import { noCursor } from "@/lib/paging"

export type VersionMeta = components["schemas"]["VersionMeta"]

const pageSize = 50

export function useVersionHistory(id: string) {
  return useInfiniteQuery({
    queryKey: dashboardKeys.history(id),
    initialPageParam: noCursor,
    queryFn: ({ pageParam, signal }) =>
      api
        .GET("/dashboards/{id}/versions", {
          params: {
            path: { id },
            query: {
              limit: pageSize,
              ...(pageParam === undefined ? {} : { cursor: pageParam }),
            },
          },
          signal,
        })
        .then(unwrap),
    getNextPageParam: (last) => last.next_cursor ?? undefined,
    staleTime: 15_000,
  })
}

export function versionPageQuery(id: string, page: number, size: number) {
  return queryOptions({
    queryKey: dashboardKeys.historyPage(id, page, size),
    queryFn: ({ signal }) =>
      api
        .GET("/dashboards/{id}/versions", {
          params: {
            path: { id },
            query: { limit: size, offset: (page - 1) * size },
          },
          signal,
        })
        .then(unwrap),
    placeholderData: (previous) => previous,
    staleTime: 15_000,
  })
}
