import { createFileRoute } from "@tanstack/react-router"

import { RoleGate } from "@/components/role-gate"
import { DatasourcesPage } from "@/datasources/datasources-page"
import { parseDatasourcesSearch } from "@/datasources/datasources-search"
import { useDocumentTitle } from "@/lib/document-title"

export const Route = createFileRoute("/_authed/_shell/datasources/")({
  staticData: { crumbs: [{ label: "Datasources" }] },
  validateSearch: parseDatasourcesSearch,
  component: DatasourcesRoute,
})

function DatasourcesRoute() {
  const search = Route.useSearch()
  useDocumentTitle("Datasources - Observebase")
  return (
    <RoleGate min="admin">
      <DatasourcesPage search={search} />
    </RoleGate>
  )
}
