import { createFileRoute } from "@tanstack/react-router"

import { useDocumentTitle } from "@/lib/document-title"
import { requireStudio } from "@/studio/require-studio"
import { CustomAgentPage } from "@/studio/custom-agent-page"

export const Route = createFileRoute(
  "/_authed/_shell/agents/custom/$customAgentId/"
)({
  staticData: {
    crumbs: [{ label: "Custom agent" }],
  },
  beforeLoad: requireStudio,
  component: CustomAgentRoute,
})

function CustomAgentRoute() {
  useDocumentTitle("Custom agent - Observebase")
  const { customAgentId } = Route.useParams()
  return <CustomAgentPage key={customAgentId} id={customAgentId} />
}
