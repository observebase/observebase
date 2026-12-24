import { createFileRoute } from "@tanstack/react-router"

import { ConsentPage } from "@/connect/consent"
import { useDocumentTitle } from "@/lib/document-title"

export const Route = createFileRoute("/_signedIn/connect/$requestId")({
  component: ConnectRoute,
})

function ConnectRoute() {
  useDocumentTitle("Connect an agent - Observebase")
  const { requestId } = Route.useParams()
  return <ConsentPage key={requestId} requestId={requestId} />
}
