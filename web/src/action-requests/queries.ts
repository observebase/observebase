import {
  infiniteQueryOptions,
  queryOptions,
  useMutation,
  useQueryClient,
} from "@tanstack/react-query"

import { api } from "@/api/client"
import { unwrap } from "@/api/errors"
import { actionRequestKeys, type ActionRequestFilter } from "@/api/keys"
import type { components } from "@/api/schema.gen"
import { noCursor } from "@/lib/paging"
import { useActivitySubscription } from "@/live/activity-stream"

export type ActionRequest = components["schemas"]["ActionRequest"]
export type Decision = ActionRequest["allowed_actions"][number]

const pageSize = 50

export function actionRequestsQuery(filter: ActionRequestFilter) {
  return infiniteQueryOptions({
    queryKey: actionRequestKeys.list(filter),
    initialPageParam: noCursor,
    queryFn: ({ pageParam, signal }) =>
      api
        .GET("/action-requests", {
          params: {
            query: {
              limit: pageSize,
              ...(filter === "waiting" ? { state: filter } : {}),
              ...(pageParam === undefined ? {} : { cursor: pageParam }),
            },
          },
          signal,
        })
        .then(unwrap),
    getNextPageParam: (page) => page.next_cursor ?? undefined,
  })
}

export function runActionRequestsQuery(runId: string) {
  return queryOptions({
    queryKey: actionRequestKeys.ofRun(runId),
    queryFn: ({ signal }) =>
      api
        .GET("/action-requests", {
          params: { query: { limit: pageSize, run_id: runId } },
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
