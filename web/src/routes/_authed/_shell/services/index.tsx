import { useCallback } from "react"
import { createFileRoute } from "@tanstack/react-router"

import { useDocumentTitle } from "@/lib/document-title"
import { parseServicesSearch, type ServicesSearch } from "@/services/search"
import { ServicesPage } from "@/services/services-page"

export const Route = createFileRoute("/_authed/_shell/services/")({
  staticData: { crumbs: [{ label: "Services" }] },
  validateSearch: parseServicesSearch,
  component: ServicesRoute,
})

function ServicesRoute() {
  const search = Route.useSearch()
  const navigate = Route.useNavigate()
  const onSearch = useCallback(
    (next: ServicesSearch) => void navigate({ search: next, replace: true }),
    [navigate]
  )
  useDocumentTitle("Services - Observebase")
  return <ServicesPage search={search} onSearch={onSearch} />
}
