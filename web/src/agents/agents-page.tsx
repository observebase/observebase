import { useRef } from "react"
import { useQuery } from "@tanstack/react-query"
import { Link, useRouteContext } from "@tanstack/react-router"
import { PlugIcon, PlusIcon } from "lucide-react"

import { studioName, useServerOffers } from "@/api/me"
import { PageHeader } from "@/components/page-header"
import { Button, buttonVariants } from "@/components/ui/button"
import { pagingOf } from "@/lib/paging"
import { roleAtLeast } from "@/lib/roles"
import { cn } from "@/lib/utils"

import { AgentList } from "./agent-list"
import { isFiltered, type AgentListSearch } from "./agent-list-search"
import { ConnectPanel, type ConnectKind } from "./connect-panel"
import { EmptyStudio } from "./empty-studio"
import { agentListPageQuery, type AgentListItem } from "./queries"

type Props = {
  search: AgentListSearch
  onSearch: (next: AgentListSearch) => void
  onConnectingChange: (connecting: ConnectKind | null) => void
}

function NewAgentLink() {
  return (
    <Link to="/agents/new" className={cn(buttonVariants())}>
      <PlusIcon aria-hidden="true" />
      New agent
    </Link>
  )
}

type Studio =
  | { kind: "deciding" }
  | { kind: "list" }
  | { kind: "empty"; agents: readonly AgentListItem[] }

function useStudioView(search: AgentListSearch, creates: boolean): Studio {
  const { page, pageSize } = pagingOf(search)
  const unfiltered = creates && !isFiltered(search) && page === 1
  const query = useQuery({
    ...agentListPageQuery({}, 1, pageSize),
    enabled: unfiltered,
  })
  if (!unfiltered) return { kind: "list" }
  const rows = query.data?.agents
  if (rows === undefined) {
    return query.errorUpdateCount === 0
      ? { kind: "deciding" }
      : { kind: "list" }
  }
  if (!rows.every((row) => row.kind === "builtin")) return { kind: "list" }
  return query.isStale && query.isFetching
    ? { kind: "deciding" }
    : { kind: "empty", agents: rows }
}

export function AgentsPage({ search, onSearch, onConnectingChange }: Props) {
  const { principal } = useRouteContext({ from: "/_authed" })
  const connectButton = useRef<HTMLButtonElement>(null)
  const { studio, mcp_server: offersMcp } = useServerOffers()
  const connects = offersMcp || (studio && roleAtLeast(principal.role, "admin"))
  const creates = studio && roleAtLeast(principal.role, "editor")
  const view = useStudioView(search, creates)
  const listed = view.kind === "list"

  return (
    <>
      <PageHeader
        title={studioName(studio)}
        actions={
          <>
            {connects ? (
              <Button
                ref={connectButton}
                variant={listed ? "outline" : "ghost"}
                onClick={() => onConnectingChange(offersMcp ? "mcp" : "a2a")}
              >
                <PlugIcon aria-hidden="true" />
                Connect an agent
              </Button>
            ) : null}
            {creates && listed ? <NewAgentLink /> : null}
          </>
        }
      />
      {view.kind === "empty" ? (
        <EmptyStudio agents={view.agents} />
      ) : (
        <div hidden={view.kind === "deciding"}>
          <AgentList search={search} onSearch={onSearch} />
        </div>
      )}
      {search.connect === undefined || !connects ? null : (
        <ConnectPanel
          onClose={() => onConnectingChange(null)}
          trigger={connectButton}
          start={search.connect === "a2a" ? "a2a" : "mcp"}
        />
      )}
    </>
  )
}
