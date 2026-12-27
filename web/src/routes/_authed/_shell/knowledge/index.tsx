import { useCallback } from "react"
import { createFileRoute } from "@tanstack/react-router"

import { parseKnowledgeFilter, type KnowledgeFilter } from "@/knowledge/entry"
import { KnowledgePage } from "@/knowledge/knowledge-page"

export const Route = createFileRoute("/_authed/_shell/knowledge/")({
  staticData: { crumbs: [{ label: "Knowledge Base" }] },
  validateSearch: parseKnowledgeFilter,
  component: KnowledgeRoute,
})

function KnowledgeRoute() {
  const filter = Route.useSearch()
  const navigate = Route.useNavigate()
  const onFilter = useCallback(
    (next: KnowledgeFilter) => void navigate({ search: next, replace: true }),
    [navigate]
  )
  return <KnowledgePage filter={filter} onFilter={onFilter} />
}
