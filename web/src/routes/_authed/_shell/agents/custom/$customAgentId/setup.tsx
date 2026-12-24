import { createFileRoute } from "@tanstack/react-router"

import { useDocumentTitle } from "@/lib/document-title"
import { requireStudio } from "@/studio/require-studio"
import { CustomAgentSetupPage } from "@/studio/custom-agent-setup-page"

export const Route = createFileRoute(
  "/_authed/_shell/agents/custom/$customAgentId/setup"
)({
  staticData: {
    crumbs: [{ label: "Agent Studio", to: "/agents" }],
    pageTitle: true,
  },
  beforeLoad: requireStudio,
  component: CustomAgentSetupRoute,
})

function CustomAgentSetupRoute() {
  useDocumentTitle("Custom agent setup - Observebase")
  const { customAgentId } = Route.useParams()
  return <CustomAgentSetupPage key={customAgentId} id={customAgentId} />
}
