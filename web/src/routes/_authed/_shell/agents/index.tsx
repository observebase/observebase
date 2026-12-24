import { createFileRoute } from "@tanstack/react-router"

import { studioName, useServerOffers } from "@/api/me"
import { AgentsPage } from "@/agents/agents-page"
import { parseAgentListSearch } from "@/agents/agent-list-search"
import { useDocumentTitle } from "@/lib/document-title"

export const Route = createFileRoute("/_authed/_shell/agents/")({
  staticData: { crumbs: [{ label: "Agent Studio" }] },
  validateSearch: parseAgentListSearch,
  component: AgentsRoute,
})

function AgentsRoute() {
  useDocumentTitle(`${studioName(useServerOffers().studio)} - Observebase`)
  const search = Route.useSearch()
  const navigate = Route.useNavigate()
  return (
    <AgentsPage
      search={search}
      onSearch={(next) => void navigate({ search: next, replace: true })}
      onConnectingChange={(kind) =>
        void navigate({
          search: {
            ...search,
            connect: kind === null ? undefined : kind === "a2a" ? "a2a" : "1",
          },
          replace: kind === null,
        })
      }
    />
  )
}
