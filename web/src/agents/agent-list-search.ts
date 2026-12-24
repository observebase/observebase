import { isOneOf } from "@/lib/parse"
import { validatePagingSearch, type PagingSearch } from "@/lib/paging"

import type { AgentListItem } from "./queries"

export type AgentKind = AgentListItem["kind"]
export type AgentState = AgentListItem["state"]

export const agentKinds: readonly AgentKind[] = [
  "builtin",
  "custom",
  "mcp",
  "service_account",
  "a2a",
]

export const agentStates: readonly AgentState[] = [
  "active",
  "paused",
  "paused_budget",
  "paused_admin",
  "stopped_lost_access",
  "unreachable",
]

export type AgentListSearch = PagingSearch & {
  q?: string | undefined
  kind?: AgentKind | undefined
  owner?: "me" | undefined
  state?: AgentState | undefined
  connect?: "1" | "a2a" | undefined
}

const maxQueryLength = 200

export function parseAgentListSearch(
  search: Record<string, unknown>
): AgentListSearch {
  const q = typeof search.q === "string" ? search.q.trim() : ""
  const connect = String(search.connect)
  return {
    q: q.length > 0 && q.length <= maxQueryLength ? q : undefined,
    kind: isOneOf(agentKinds, search.kind) ? search.kind : undefined,
    owner: search.owner === "me" ? "me" : undefined,
    state: isOneOf(agentStates, search.state) ? search.state : undefined,
    connect: connect === "1" || connect === "a2a" ? connect : undefined,
    ...validatePagingSearch(search),
  }
}

export function isFiltered(search: AgentListSearch): boolean {
  return (
    search.q !== undefined ||
    search.kind !== undefined ||
    search.owner !== undefined ||
    search.state !== undefined
  )
}
