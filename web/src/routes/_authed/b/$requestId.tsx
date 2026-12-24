import { createFileRoute } from "@tanstack/react-router"

import { BuildPage } from "@/observebase/build-page"

export const Route = createFileRoute("/_authed/b/$requestId")({
  component: BuildRoute,
})

function BuildRoute() {
  const { requestId } = Route.useParams()
  return <BuildPage key={requestId} requestId={requestId} />
}
