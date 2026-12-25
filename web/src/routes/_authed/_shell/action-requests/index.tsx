import { createFileRoute } from "@tanstack/react-router"

import { ActionRequestList } from "@/action-requests/action-request-list"
import { PageHeader } from "@/components/page-header"
import { useDocumentTitle } from "@/lib/document-title"

export const Route = createFileRoute("/_authed/_shell/action-requests/")({
  staticData: { crumbs: [{ label: "Action requests" }] },
  validateSearch: (
    search: Record<string, unknown>
  ): { state?: "all" | undefined } => ({
    state: search.state === "all" ? "all" : undefined,
  }),
  component: ActionRequestsPage,
})

function ActionRequestsPage() {
  const { state = "waiting" } = Route.useSearch()
  const navigate = Route.useNavigate()
  useDocumentTitle("Action requests - Observebase")
  return (
    <>
      <PageHeader title="Action requests" />
      <ActionRequestList
        filter={state}
        onFilter={(next) =>
          void navigate({
            search: { state: next === "all" ? next : undefined },
            replace: true,
          })
        }
      />
    </>
  )
}
