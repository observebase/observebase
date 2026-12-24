import { createFileRoute, useRouteContext } from "@tanstack/react-router"

import { useDocumentTitle } from "@/lib/document-title"
import { ImportPage } from "@/import/import-page"
import { roleAtLeast } from "@/lib/roles"

export const Route = createFileRoute("/_authed/_shell/import/")({
  staticData: {
    crumbs: [
      { label: "Dashboards", to: "/dashboards" },
      { label: "Import from Grafana" },
    ],
  },
  component: ImportRoute,
})

function ImportRoute() {
  useDocumentTitle("Import from Grafana - Observebase")
  const { principal } = useRouteContext({ from: "/_authed" })
  return <ImportPage admin={roleAtLeast(principal.role, "admin")} />
}
