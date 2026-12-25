import {
  infiniteQueryOptions,
  queryOptions,
  useMutation,
  useQueryClient,
} from "@tanstack/react-query"

import { api } from "@/api/client"
import { unwrap } from "@/api/errors"
import { alertKeys } from "@/api/keys"
import { noCursor } from "@/lib/paging"

import type { AlertStateFilter } from "./alert-view"
import type { RuleSave } from "./rule-view"

const pageSize = 50
const refreshMs = 30_000

export function alertsQuery(state: AlertStateFilter) {
  return infiniteQueryOptions({
    queryKey: alertKeys.list(state),
    initialPageParam: noCursor,
    queryFn: ({ pageParam, signal }) =>
      api
        .GET("/alerts", {
          params: {
            query: {
              ...(state === "all" ? {} : { state }),
              limit: pageSize,
              ...(pageParam === undefined ? {} : { cursor: pageParam }),
            },
          },
          signal,
        })
        .then(unwrap),
    getNextPageParam: (page) => page.next_cursor ?? undefined,
    refetchInterval: refreshMs,
  })
}

export function alertQuery(id: string) {
  return queryOptions({
    queryKey: alertKeys.detail(id),
    queryFn: ({ signal }) =>
      api
        .GET("/alerts/{id}", { params: { path: { id } }, signal })
        .then(unwrap),
    refetchInterval: refreshMs,
  })
}

export function alertVerdictsQuery(id: string) {
  return queryOptions({
    queryKey: alertKeys.verdicts(id),
    queryFn: ({ signal }) =>
      api
        .GET("/alerts/{id}/verdicts", { params: { path: { id } }, signal })
        .then(unwrap),
    refetchInterval: refreshMs,
  })
}

export const alertRulesQuery = queryOptions({
  queryKey: alertKeys.rules,
  queryFn: ({ signal }) => api.GET("/alert-rules", { signal }).then(unwrap),
  refetchInterval: refreshMs,
})

export function useSaveAlertRule() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (save: RuleSave) =>
      save.id === undefined
        ? api.POST("/alert-rules", { body: save.body }).then(unwrap)
        : api
            .PATCH("/alert-rules/{id}", {
              params: { path: { id: save.id } },
              body: save.body,
            })
            .then(unwrap),
    onSettled: () => queryClient.invalidateQueries({ queryKey: alertKeys.all }),
  })
}

export function useDeleteAlertRule() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (id: string) =>
      api
        .DELETE("/alert-rules/{id}", { params: { path: { id } } })
        .then(unwrap),
    onSettled: () => queryClient.invalidateQueries({ queryKey: alertKeys.all }),
  })
}
