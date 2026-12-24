import { createFileRoute } from "@tanstack/react-router"

import { RoleGate } from "@/components/role-gate"
import { useDocumentTitle } from "@/lib/document-title"
import { requireStudio } from "@/studio/require-studio"
import { NewCustomAgentPage } from "@/studio/new-custom-agent-page"

export const Route = createFileRoute("/_authed/_shell/agents/new")({
  staticData: {
    crumbs: [{ label: "Agent Studio", to: "/agents" }, { label: "New agent" }],
  },
  beforeLoad: requireStudio,
  component: NewAgentRoute,
})

function NewAgentRoute() {
  useDocumentTitle("New agent - Observebase")
  return (
    <RoleGate min="editor" note="Only Editors and Admins can create an agent.">
      <NewCustomAgentPage />
    </RoleGate>
  )
}
