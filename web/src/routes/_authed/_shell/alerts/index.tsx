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
  const { state = "firing" } = Route.useSearch()
  const navigate = Route.useNavigate()
  return (
    <AlertList
      state={state}
      onStateChange={(next) =>
        void navigate({
          search: next === "firing" ? {} : { state: next },
          replace: true,
        })
      }
    />
  )
}
