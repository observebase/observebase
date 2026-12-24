import { queryOptions, useMutation } from "@tanstack/react-query"

import { api } from "@/api/client"
import { unwrap } from "@/api/errors"
import { auditKeys } from "@/api/keys"
import type { components } from "@/api/schema.gen"

export type AuditCheckpoint = components["schemas"]["AuditCheckpoint"]
export type AuditVerification = components["schemas"]["AuditVerification"]

export function latestCheckpointQuery() {
  return queryOptions({
    queryKey: auditKeys.checkpoints(),
    queryFn: ({ signal }) =>
      api
        .GET("/audit/checkpoints", { params: { query: { limit: 1 } }, signal })
        .then(unwrap),
  })
}

export function useVerifyRecord() {
  return useMutation({
    mutationFn: () => api.GET("/audit/verification").then(unwrap),
  })
}
