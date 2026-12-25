import {
  queryOptions,
  useMutation,
  useQueryClient,
} from "@tanstack/react-query"

import { api } from "@/api/client"
import { unwrap } from "@/api/errors"
import { actionRequestKeys } from "@/api/keys"
import type { components } from "@/api/schema.gen"

export type ApprovalRule = components["schemas"]["ActionApprovalRule"]
export type ApprovalRules = components["schemas"]["ActionApprovalRules"]

export function approvalRulesQuery() {
  return queryOptions({
    queryKey: actionRequestKeys.approvalRules(),
    queryFn: ({ signal }) =>
      api.GET("/action-approval-rules", { signal }).then(unwrap),
    staleTime: Infinity,
    refetchOnMount: "always",
  })
}

export function useSaveApprovalRules() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (body: { revision: number; rules: ApprovalRule[] }) =>
      api.PUT("/action-approval-rules", { body }).then(unwrap),
    onSuccess: (saved) => {
      queryClient.setQueryData(approvalRulesQuery().queryKey, saved)
      return queryClient.invalidateQueries({
        queryKey: actionRequestKeys.all,
        predicate: (query) => query.queryKey[1] !== "approval-rules",
      })
    },
  })
}
