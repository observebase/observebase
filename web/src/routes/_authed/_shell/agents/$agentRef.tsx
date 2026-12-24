import { createFileRoute } from "@tanstack/react-router"

import { AgentDetailPage } from "@/agents/agent-detail-page"
import { agentRefPath, parseAgentRef } from "@/agents/agent-ref"
import { useDocumentTitle } from "@/lib/document-title"
import { requireStudio } from "@/studio/require-studio"

const observerRef = agentRefPath({ kind: "observer" })

export const Route = createFileRoute("/_authed/_shell/agents/$agentRef")({
  staticData: {
    crumbs: [{ label: "Agent Studio", to: "/agents" }, { label: "Agent" }],
  },
  beforeLoad: ({ context, params }) =>
    params.agentRef === observerRef ? requireStudio({ context }) : undefined,
  component: AgentRoute,
})

function AgentRoute() {
  useDocumentTitle("Agent - Observebase")
  const { agentRef } = Route.useParams()
  return <AgentDetailPage key={agentRef} agentRef={parseAgentRef(agentRef)} />
}
