import { Link, useRouteContext } from "@tanstack/react-router"
import { TextSearchIcon } from "lucide-react"

import { MoreActions } from "@/components/more-actions"
import { DropdownMenuItem } from "@/components/ui/dropdown-menu"

import { ExportItems, type useAuditExport } from "./audit-export"
import { auditInLogsLink } from "./open-in-logs"
import type { AuditView } from "./search"

export function AuditMenu({
  applied,
  canExport,
  exporter,
}: {
  applied: Pick<AuditView, "q" | "from" | "to">
  canExport: boolean
  exporter: ReturnType<typeof useAuditExport>
}) {
  const { principal } = useRouteContext({ from: "/_authed" })
  return (
    <MoreActions>
      {principal.role === "auditor" ? null : (
        <DropdownMenuItem
          className="narrow:min-h-11"
          render={<Link {...auditInLogsLink(applied)} />}
        >
          <TextSearchIcon aria-hidden="true" />
          Open in Logs
        </DropdownMenuItem>
      )}
      <ExportItems
        disabled={!canExport || exporter.pending}
        onExport={(format) => void exporter.start(format)}
      />
    </MoreActions>
  )
}
