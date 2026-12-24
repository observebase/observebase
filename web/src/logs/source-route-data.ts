import type { QueryClient } from "@tanstack/react-query"

import { auditDatasourceUid } from "@/audit/audit-source"
import { prefetchExplorer } from "@/datasources/prefetch-explorer"
import { roleAtLeast, type PrincipalRole } from "@/lib/roles"
import type { Crumb } from "@/shell/crumbs"

export function logsSourceCrumbs(params: { datasourceUid?: string }): Crumb[] {
  return params.datasourceUid === auditDatasourceUid
    ? [
        { label: "Audit" },
        { label: "Log", to: "/audit" },
        { label: "Explorer" },
      ]
    : [{ label: "Logs", to: "/logs" }]
}

export function prefetchLogsSource(
  queryClient: QueryClient,
  role: PrincipalRole,
  uid: string
) {
  if (uid === auditDatasourceUid && !roleAtLeast(role, "admin")) return
  prefetchExplorer(queryClient)
}
