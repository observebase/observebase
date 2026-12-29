import { createFileRoute } from "@tanstack/react-router"

import { KnowledgeProposalPage } from "@/knowledge/knowledge-proposal-page"

export const Route = createFileRoute(
  "/_authed/_shell/knowledge/proposals/$proposalId"
)({
  staticData: {
    crumbs: [
      { label: "Knowledge Base", to: "/knowledge" },
      { label: "Suggestion" },
    ],
    pageTitle: true,
  },
  component: KnowledgeProposalRoute,
})

function KnowledgeProposalRoute() {
  const { proposalId } = Route.useParams()
  return <KnowledgeProposalPage key={proposalId} proposalId={proposalId} />
}
