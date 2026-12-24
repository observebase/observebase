import { auditDatasourceUid } from "@/audit/audit-source"
import { RoleGate } from "@/components/role-gate"

import { LogsPage } from "./logs-page"

export function LogsSource({ uid }: { uid: string }) {
  if (uid !== auditDatasourceUid) return <LogsPage uid={uid} />
  return (
    <RoleGate min="admin" hideCrumb>
      <LogsPage uid={uid} />
    </RoleGate>
  )
}
