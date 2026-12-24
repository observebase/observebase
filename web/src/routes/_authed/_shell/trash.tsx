import { useCallback } from "react"
import { createFileRoute } from "@tanstack/react-router"

import { PageHeader } from "@/components/page-header"
import { useDocumentTitle } from "@/lib/document-title"
import { parseTrashSearch, type TrashSearch } from "@/trash/trash-items"
import { TrashList } from "@/trash/trash-list"

export const Route = createFileRoute("/_authed/_shell/trash")({
  staticData: { crumbs: [{ label: "Trash" }] },
  validateSearch: parseTrashSearch,
  component: TrashPage,
})

function TrashPage() {
  const search = Route.useSearch()
  const navigate = Route.useNavigate()
  const onSearch = useCallback(
    (next: TrashSearch) => void navigate({ search: next, replace: true }),
    [navigate]
  )
  useDocumentTitle("Trash - Observebase")
  return (
    <>
      <PageHeader title="Trash" />
      <TrashList search={search} onSearch={onSearch} />
    </>
  )
}
