import { createFileRoute } from "@tanstack/react-router"

import { AlertPage } from "@/alerts/alert-page"
import { useDocumentTitle } from "@/lib/document-title"

export const Route = createFileRoute("/_authed/_shell/alerts/$alertId")({
  staticData: {
    crumbs: [{ label: "Alerts", to: "/alerts" }, { label: "Alert" }],
  },
  component: AlertRoute,
})

function AlertRoute() {
  useDocumentTitle("Alert - Observebase")
  const { alertId } = Route.useParams()
  return <AlertPage key={alertId} id={alertId} />
}
