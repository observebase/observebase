import { createFileRoute } from "@tanstack/react-router"

import { ActionRequestList } from "@/action-requests/action-request-list"
import { parseActionRequestsSearch } from "@/action-requests/action-requests-search"
import { PageHeader } from "@/components/page-header"
import { useDocumentTitle } from "@/lib/document-title"

export const Route = createFileRoute("/_authed/_shell/action-requests/")({
  staticData: { crumbs: [{ label: "Action requests" }] },
  validateSearch: parseActionRequestsSearch,
  component: ActionRequestsPage,
})

function ActionRequestsPage() {
  const search = Route.useSearch()
  const navigate = Route.useNavigate()
  useDocumentTitle("Action requests - Observebase")
  return (
    <>
      <PageHeader title="Action requests" />
      <ActionRequestList
        search={search}
        onSearch={(next) => void navigate({ search: next, replace: true })}
      />
    </>
  )
}
