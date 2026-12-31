import { queryOptions, useQuery } from "@tanstack/react-query"
import { useMemo } from "react"

import { runTakingAccountsQuery } from "@/agents/queries"
import { api } from "@/api/client"
import { unwrap } from "@/api/errors"
import { agentKeys } from "@/api/keys"
import { useServerOffers } from "@/api/me"
import type { components } from "@/api/schema.gen"
import { useAgentInfo } from "@/observebase/queries"

import { observerAgent, type MentionAgent } from "./mentions"

type AgentListItem = components["schemas"]["AgentListItem"]

const pageSize = 250

export function commentAgentsQuery(subject: string | undefined) {
  return queryOptions({
    queryKey: agentKeys.commentAgents(subject ?? ""),
    queryFn: ({ signal }) =>
      api
        .GET("/agents", {
          params: {
            query: {
              purpose: "comment_agent",
              limit: pageSize,
              ...(subject === undefined ? {} : { subject }),
            },
          },
          signal,
        })
        .then(unwrap),
    staleTime: 30_000,
    retry: false,
  })
}

export function mentionAgentOf(agent: AgentListItem): MentionAgent | null {
  const { kind, name } = agent
  switch (kind) {
    case "builtin":
      return observerAgent
    case "mcp":
      return agent.grant_id === null ? null : { kind, id: agent.grant_id, name }
    case "service_account":
      return agent.service_account_id === null
        ? null
        : { kind, id: agent.service_account_id, name }
    case "custom":
    case "a2a":
      return { kind, id: agent.id, name }
  }
}

const observerOnly: readonly MentionAgent[] = [observerAgent]

function mentionableAgents(input: {
  modelConnected: boolean
  commentAgents: readonly MentionAgent[]
  serviceAccounts: readonly { id: string; name: string }[]
}): MentionAgent[] {
  const agents = input.commentAgents.filter(
    ({ kind }) =>
      input.modelConnected || (kind !== "observer" && kind !== "custom")
  )
  return [
    ...agents.filter((agent) => agent.kind === "observer"),
    ...agents.filter((agent) => agent.kind !== "observer"),
    ...input.serviceAccounts.map(({ id, name }) => ({
      kind: "service_account" as const,
      id,
      name,
    })),
  ]
}

export function useMentionableAgents(
  subject: string | undefined,
  enabled = true
): MentionAgent[] {
  const modelConnected = useAgentInfo().data?.available === true
  const offersMcp = useServerOffers().mcp_server
  const { data: listed, isError } = useQuery({
    ...commentAgentsQuery(subject),
    enabled: enabled && subject !== undefined,
  })
  const accounts = useQuery({
    ...runTakingAccountsQuery(),
    enabled: enabled && offersMcp,
  }).data
  return useMemo(
    () =>
      mentionableAgents({
        modelConnected,
        commentAgents: isError
          ? observerOnly
          : (listed?.agents ?? []).flatMap(
              (agent) => mentionAgentOf(agent) ?? []
            ),
        serviceAccounts: offersMcp ? (accounts ?? []) : [],
      }),
    [modelConnected, listed, isError, offersMcp, accounts]
  )
}
