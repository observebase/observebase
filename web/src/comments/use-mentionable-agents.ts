import { useQuery } from "@tanstack/react-query"
import { useMemo } from "react"

import { meQuery, useServerOffers } from "@/api/me"
import {
  activeA2AAgentsQuery,
  connectedQuery,
  runTakingAccountsQuery,
} from "@/agents/queries"
import { roleAtLeast } from "@/lib/roles"
import { useAgentInfo } from "@/observebase/queries"

import { observerAgent, type MentionAgent } from "./mentions"

export function mentionableAgents(input: {
  observerAvailable: boolean
  connected: readonly { grant_id: string; client_name: string }[]
  serviceAccounts: readonly { id: string; name: string }[]
  a2aAgents: readonly { id: string; name: string }[]
}): MentionAgent[] {
  const agents = new Map<string, MentionAgent>()
  if (input.observerAvailable) agents.set("observer", observerAgent)
  for (const grant of input.connected) {
    agents.set(`mcp:${grant.grant_id}`, {
      kind: "mcp",
      id: grant.grant_id,
      name: grant.client_name,
    })
  }
  for (const account of input.serviceAccounts) {
    agents.set(`service_account:${account.id}`, {
      kind: "service_account",
      id: account.id,
      name: account.name,
    })
  }
  for (const agent of input.a2aAgents) {
    agents.set(`a2a:${agent.id}`, {
      kind: "a2a",
      id: agent.id,
      name: agent.name,
    })
  }
  return [...agents.values()]
}

export function useMentionableAgents(enabled = true): MentionAgent[] {
  const info = useAgentInfo()
  const { builtin_agent: builtinAgent, mcp_server: offersMcp } =
    useServerOffers()
  const grants = useQuery({ ...connectedQuery(), enabled })
  const accounts = useQuery({ ...runTakingAccountsQuery(), enabled })
  const me = useQuery(meQuery()).data
  const mayMentionA2A = me !== undefined && roleAtLeast(me.role, "admin")
  const a2a = useQuery({
    ...activeA2AAgentsQuery(),
    enabled: enabled && mayMentionA2A,
  })
  const available = info.data?.available === true && builtinAgent
  const connected = offersMcp ? grants.data : undefined
  const serviceAccounts = offersMcp ? accounts.data : undefined
  const a2aAgents = a2a.data
  return useMemo(
    () =>
      mentionableAgents({
        observerAvailable: available,
        connected: connected ?? [],
        serviceAccounts: serviceAccounts ?? [],
        a2aAgents: a2aAgents ?? [],
      }),
    [available, connected, serviceAccounts, a2aAgents]
  )
}
