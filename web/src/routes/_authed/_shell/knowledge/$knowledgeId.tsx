import { createFileRoute } from "@tanstack/react-router"

import { KnowledgeEntryPage } from "@/knowledge/knowledge-entry-page"

export const Route = createFileRoute("/_authed/_shell/knowledge/$knowledgeId")({
  staticData: {
    crumbs: [{ label: "Knowledge Base", to: "/knowledge" }],
    pageTitle: true,
  },
  component: KnowledgeEntryRoute,
})

function KnowledgeEntryRoute() {
  const { knowledgeId } = Route.useParams()
  return <KnowledgeEntryPage key={knowledgeId} knowledgeId={knowledgeId} />
}
