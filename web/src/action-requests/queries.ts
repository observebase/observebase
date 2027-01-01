import {
  queryOptions,
  useMutation,
  useQueryClient,
} from "@tanstack/react-query"

import { api } from "@/api/client"
import { unwrap } from "@/api/errors"
import { actionRequestKeys, type ActionRequestFilter } from "@/api/keys"
import type { components } from "@/api/schema.gen"
import { pageOffset } from "@/lib/paging"
import { useActivitySubscription } from "@/live/activity-stream"

export type ActionRequest = components["schemas"]["ActionRequest"]
export type Decision = ActionRequest["allowed_actions"][number]

const runRequestLimit = 50

export function actionRequestsPageQuery(
  filter: ActionRequestFilter,
  page: number,
  pageSize: number
) {
  return queryOptions({
    queryKey: actionRequestKeys.list(filter, page, pageSize),
    queryFn: ({ signal }) =>
      api
        .GET("/action-requests", {
          params: {
            query: {
              limit: pageSize,
              ...(filter === "waiting" ? { state: filter } : {}),
              offset: pageOffset(page, pageSize),
            },
          },
          signal,
        })
        .then(unwrap),
    placeholderData: (previous, previousQuery) =>
      previousQuery?.queryKey[2] === filter ? previous : undefined,
  })
}

export function runActionRequestsQuery(runId: string) {
  return queryOptions({
    queryKey: actionRequestKeys.ofRun(runId),
    queryFn: ({ signal }) =>
      api
        .GET("/action-requests", {
          params: { query: { limit: runRequestLimit, run_id: runId } },
          signal,
        })
        .then(unwrap),
  })
}

export function actionRequestQuery(id: string) {
  return queryOptions({
    queryKey: actionRequestKeys.detail(id),
    queryFn: ({ signal }) =>
      api
        .GET("/action-requests/{id}", { params: { path: { id } }, signal })
        .then(unwrap),
  })
}

export function useDecideActionRequest({
  id,
  digest,
}: Pick<ActionRequest, "id" | "digest">) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (decision: Decision) => {
      const request = { params: { path: { id } }, body: { digest } }
      return decision === "approve"
        ? api.POST("/action-requests/{id}/approve", request).then(unwrap)
        : api.POST("/action-requests/{id}/reject", request).then(unwrap)
    },
    onSettled: () =>
      queryClient.invalidateQueries({ queryKey: actionRequestKeys.all }),
  })
}

export function useActionRequestsLive() {
  const queryClient = useQueryClient()
  const refresh = () =>
    void queryClient.invalidateQueries({ queryKey: actionRequestKeys.all })
  useActivitySubscription({
    types: [
      "action_request.opened",
      "action_request.approval_added",
      "action_request.approved",
      "action_request.rejected",
      "action_request.expired",
      "action_request.succeeded",
      "action_request.failed",
      "action_request.unknown",
    ],
    onEvent: refresh,
    onGap: refresh,
  })
}
