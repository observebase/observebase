import { Badge } from "@/components/ui/badge"
import { edition } from "@/edition"

import type { DatasourceStatus } from "./queries"

export function AudienceBadge({
  datasource,
}: {
  datasource: Pick<DatasourceStatus, "uid" | "source" | "audience">
}) {
  if (datasource.audience !== "admins") return null
  const Audience = edition.datasourceUserGroups?.Audience
  return (
    <Badge variant="outline">
      {datasource.source === "app" && Audience !== undefined ? (
        <Audience uid={datasource.uid} />
      ) : (
        "Admins only"
      )}
    </Badge>
  )
}
