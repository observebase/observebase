import { createFileRoute } from "@tanstack/react-router"

import { AlertList } from "@/alerts/alert-list"
import { parseAlertsSearch } from "@/alerts/alert-view"
import { useDocumentTitle } from "@/lib/document-title"

export const Route = createFileRoute("/_authed/_shell/alerts/")({
  staticData: { crumbs: [{ label: "Alerts" }] },
  validateSearch: parseAlertsSearch,
  component: AlertsRoute,
})

function AlertsRoute() {
  useDocumentTitle("Alerts - Observebase")
  const search = Route.useSearch()
  const navigate = Route.useNavigate()
  return (
    <AlertList
      search={search}
      onSearch={(next) => void navigate({ search: next, replace: true })}
    />
  )
}
