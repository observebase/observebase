import {
  queryOptions,
  useMutation,
  useQueryClient,
  type QueryClient,
} from "@tanstack/react-query"

import { api } from "@/api/client"
import { unwrap, type ProblemTexts } from "@/api/errors"
import { observationKeys, trashKeys } from "@/api/keys"
import { restoreDashboard } from "@/dashboards/queries"
import { pageOffset } from "@/lib/paging"
import { restoreObservations } from "@/observations/queries"

import type { RestoreTarget, TrashItem, TrashKind } from "./trash-items"

export function trashPageQuery(
  kind: TrashKind | undefined,
  page: number,
  pageSize: number
) {
  return queryOptions({
    queryKey: trashKeys.page(kind, page, pageSize),
    queryFn: ({ signal }) =>
      api
        .GET("/trash", {
          params: {
            query: {
              ...(kind === undefined ? {} : { kind }),
              limit: pageSize,
              offset: pageOffset(page, pageSize),
            },
          },
          signal,
        })
        .then(unwrap),
    placeholderData: (previous) => previous,
    staleTime: 0,
  })
}

async function restore(queryClient: QueryClient, target: RestoreTarget) {
  switch (target.kind) {
    case "dashboard":
      await restoreDashboard(queryClient, target.id)
      return
    case "observation":
      await restoreObservations(queryClient, [target.id])
      return
    case "rca":
      await api
        .POST("/observations/{id}/rcas/{revision}/restore", {
          params: {
            path: { id: target.observationId, revision: target.revision },
          },
        })
        .then(unwrap)
      await queryClient.invalidateQueries({
        queryKey: observationKeys.rcas(target.observationId),
        exact: true,
      })
  }
}

export function useRestoreTrashItem() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (target: RestoreTarget) => restore(queryClient, target),
    onSettled: () => queryClient.invalidateQueries({ queryKey: trashKeys.all }),
  })
}

export function usePurgeTrashItem() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (item: Pick<TrashItem, "kind" | "id">) =>
      api
        .DELETE("/trash/{kind}/{id}", {
          params: { path: { kind: item.kind, id: item.id } },
        })
        .then(unwrap),
    onSettled: () => queryClient.invalidateQueries({ queryKey: trashKeys.all }),
  })
}

export const trashProblems: ProblemTexts = {
  codes: {
    rca_limit:
      "This observation already keeps 50 RCA revisions. Withdraw one before restoring this one.",
  },
  notFound: "This item is no longer in the trash.",
}
