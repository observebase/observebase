import { queryOptions } from "@tanstack/react-query"

import { api } from "@/api/client"
import { unwrap } from "@/api/errors"
import { agentKeys } from "@/api/keys"
import type { components } from "@/api/schema.gen"
import { followCursor } from "@/lib/follow-cursor"
import { pageOffset } from "@/lib/paging"

const everyPageSize = 250
const everyPageLimit = 100

export type AgentsOverview = components["schemas"]["AgentsOverview"]
export type AgentListItem = components["schemas"]["AgentListItem"]
export type ObserverAgent = NonNullable<AgentsOverview["observebase_agent"]>
export type ConnectedRow =
  components["schemas"]["AgentConnectedList"]["connected"][number]
export type ServiceAccountRow =
  components["schemas"]["AgentServiceAccountList"]["service_accounts"][number]

export function agentsQuery() {
  return queryOptions({
    queryKey: agentKeys.list(),
    queryFn: ({ signal }) => api.GET("/agents", { signal }).then(unwrap),
    staleTime: 30_000,
  })
}

export type AgentListFilters = {
  q?: string
  kind?: AgentListItem["kind"]
  owner?: string
  state?: AgentListItem["state"]
}

export function agentListPageQuery(
  filters: AgentListFilters,
  page: number,
  pageSize: number
) {
  return queryOptions({
    queryKey: agentKeys.listPage(filters, page, pageSize),
    queryFn: ({ signal }) =>
      api
        .GET("/agents", {
          params: {
            query: {
              ...filters,
              limit: pageSize,
              offset: pageOffset(page, pageSize),
            },
          },
          signal,
        })
        .then(unwrap),
    placeholderData: (previous) => previous,
    staleTime: 30_000,
  })
}

export function connectedQuery() {
  return queryOptions({
    queryKey: agentKeys.connectedEvery(),
    queryFn: ({ signal }) =>
      followCursor(async (cursor) => {
        const body = await api
          .GET("/agents/connected", {
            params: {
              query: {
                limit: everyPageSize,
                ...(cursor === undefined ? {} : { cursor }),
              },
            },
            signal,
          })
          .then(unwrap)
        return { items: body.connected, next: body.next_cursor }
      }, everyPageLimit),
    staleTime: 30_000,
  })
}

export function runTakingAccountsQuery() {
  return queryOptions({
    queryKey: agentKeys.serviceAccountsEvery(),
    queryFn: ({ signal }) =>
      followCursor(async (cursor) => {
        const body = await api
          .GET("/agents/service-accounts", {
            params: {
              query: {
                limit: everyPageSize,
                ...(cursor === undefined ? {} : { cursor }),
              },
            },
            signal,
          })
          .then(unwrap)
        return { items: body.service_accounts, next: body.next_cursor }
      }, everyPageLimit),
    staleTime: 30_000,
  })
}

export function activeA2AAgentsQuery() {
  return queryOptions({
    queryKey: agentKeys.a2aEvery(),
    queryFn: ({ signal }) =>
      followCursor(async (cursor) => {
        const body = await api
          .GET("/agents", {
            params: {
              query: {
                kind: "a2a",
                state: "active",
                limit: everyPageSize,
                ...(cursor === undefined ? {} : { cursor }),
              },
            },
            signal,
          })
          .then(unwrap)
        return { items: body.agents, next: body.next_cursor }
      }, everyPageLimit),
    staleTime: 30_000,
  })
}
