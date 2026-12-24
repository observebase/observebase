import { createFileRoute } from "@tanstack/react-router"

import { useDocumentTitle } from "@/lib/document-title"
import { requireStudio } from "@/studio/require-studio"
import { ModifyCustomAgentPage } from "@/studio/modify-custom-agent-page"

export const Route = createFileRoute(
  "/_authed/_shell/agents/custom/$customAgentId/modify"
)({
  staticData: {
    crumbs: [
      { label: "Agent Studio", to: "/agents" },
      { label: "Modify custom agent" },
    ],
  },
  beforeLoad: requireStudio,
  component: ModifyCustomAgentRoute,
})

function ModifyCustomAgentRoute() {
  useDocumentTitle("Modify custom agent - Observebase")
  const { customAgentId } = Route.useParams()
  return <ModifyCustomAgentPage key={customAgentId} id={customAgentId} />
}
