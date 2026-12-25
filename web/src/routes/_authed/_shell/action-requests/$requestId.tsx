import { createFileRoute } from "@tanstack/react-router"

import { ActionRequestPage } from "@/action-requests/action-request-page"
import { PageHeader } from "@/components/page-header"
import { useDocumentTitle } from "@/lib/document-title"

export const Route = createFileRoute(
  "/_authed/_shell/action-requests/$requestId"
)({
  staticData: {
    crumbs: [
      { label: "Action requests", to: "/action-requests" },
      { label: "Request" },
    ],
  },
  component: ActionRequestRoute,
})

function ActionRequestRoute() {
  const { requestId } = Route.useParams()
  useDocumentTitle("Action request - Observebase")
  return (
    <div className="mx-auto w-full max-w-[860px]">
      <PageHeader title="Request" />
      <ActionRequestPage key={requestId} requestId={requestId} />
    </div>
  )
}
