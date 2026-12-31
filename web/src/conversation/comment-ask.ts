import { useState } from "react"
import { useQuery } from "@tanstack/react-query"

import { agentMentionsIn, agentToken } from "@/comments/mentions"
import {
  commentAgentsQuery,
  mentionAgentOf,
} from "@/comments/use-mentionable-agents"

import { deliveryGate, type GateInput, type ThreadAgent } from "./delivery"
import {
  responderOf,
  subjectParam,
  takesModel,
  type AgentListItem,
  type Responder,
} from "./responder"
import type { Subject } from "./send-plan"

type AgentsState = "loading" | "failed" | "ready"

export type ThreadSeed = {
  id: string
  agent: ThreadAgent | null
  agentOff: boolean
}

export type CommentAsk = {
  state: AgentsState
  shown: boolean
  ticked: boolean
  tickable: boolean
  on: boolean
  waiting: boolean
  setTicked: (ticked: boolean) => void
  current: Responder | null
  retry: () => void
  token: string | null
}

function commentAgentToken(agent: AgentListItem): string | null {
  const mentioned = mentionAgentOf(agent)
  return mentioned === null ? null : agentToken(mentioned)
}

export function threadAgentIn(
  agents: readonly AgentListItem[],
  thread: ThreadSeed | null
): AgentListItem | null {
  const followed = thread?.agent ?? null
  if (followed === null) return null
  return (
    agents.find((agent) => {
      switch (followed.kind) {
        case "builtin":
          return agent.kind === "builtin"
        case "mcp":
          return agent.kind === "mcp" && agent.grant_id === followed.id
        case "service_account":
          return (
            agent.kind === "service_account" &&
            agent.service_account_id === followed.id
          )
        case "custom":
        case "a2a":
          return agent.kind === followed.kind && agent.id === followed.id
      }
    }) ?? null
  )
}

function defaultAgentIn(
  agents: readonly AgentListItem[],
  id: string | null | undefined,
  modelOff: boolean
): AgentListItem | null {
  const main = agents.find((agent) => agent.id === id) ?? agents[0] ?? null
  if (!modelOff || !takesModel(main)) return main
  return agents.find((agent) => !takesModel(agent)) ?? main
}

export function asksBlocked(
  gate: GateInput,
  responder: Responder | null
): boolean {
  const delivery = { to: "agent", visibleTo: "everyone" } as const
  if (deliveryGate(gate, delivery).kind === "blocked") return true
  return takesModel(responder) && gate.agentAvailable === false
}

export function shownAsk(
  typed: string,
  ask: CommentAsk | undefined
): CommentAsk | null {
  if (ask === undefined) return null
  if (agentMentionsIn(typed) === 0) return ask
  return {
    ...ask,
    state: "ready",
    shown: false,
    waiting: false,
    ticked: true,
  }
}

type Tick = { scope: string; wanted: boolean | null }

export function asksAtFirst(
  thread: ThreadSeed | null,
  followsOther: boolean
): boolean {
  return (
    thread !== null &&
    thread.agent !== null &&
    !thread.agentOff &&
    !followsOther
  )
}

function stateOf(query: {
  isPending: boolean
  isError: boolean
  fetchStatus: string
}): AgentsState {
  if (query.isError) return "failed"
  return query.isPending && query.fetchStatus !== "idle" ? "loading" : "ready"
}

function useCommentAgents(
  subject: string | undefined,
  gate: GateInput,
  thread: ThreadSeed | null
) {
  const query = useQuery({
    ...commentAgentsQuery(subject),
    enabled: subject !== undefined && gate.canComment,
  })
  const listed = query.data
  const agents = listed?.agents ?? []
  const seeded = threadAgentIn(agents, thread)
  return {
    state: stateOf(query),
    followsOther:
      listed !== undefined && asksAtFirst(thread, false) && seeded === null,
    chosen:
      seeded ??
      defaultAgentIn(
        agents,
        listed?.default_agent_id,
        gate.agentAvailable === false
      ),
    retry: () => void query.refetch(),
  }
}

export function useCommentAsk(
  subject: Subject | null,
  gate: GateInput,
  thread: ThreadSeed | null = null,
  startsTicked = false
): CommentAsk {
  const param = subject === null ? undefined : subjectParam(subject)
  const scope = thread?.id ?? "new"
  const [tick, setTick] = useState<Tick>({ scope, wanted: null })
  const wanted = tick.scope === scope ? tick.wanted : null
  const { state, followsOther, chosen, retry } = useCommentAgents(
    param,
    gate,
    thread
  )
  const current = chosen === null ? null : responderOf(chosen)
  const shown = state === "loading" || current !== null
  const tickable = state !== "failed" && shown && !asksBlocked(gate, current)
  const ticked =
    (wanted ?? (startsTicked || asksAtFirst(thread, followsOther))) && tickable
  return {
    state,
    shown,
    ticked,
    tickable,
    on: ticked && current !== null,
    waiting: ticked && state === "loading",
    setTicked: (next) => setTick({ scope, wanted: next }),
    current,
    retry,
    token: chosen === null ? null : commentAgentToken(chosen),
  }
}
