import { useState, useSyncExternalStore } from "react"
import { queryOptions, useQuery } from "@tanstack/react-query"
import { useRouteContext } from "@tanstack/react-router"
import * as z from "zod/mini"

import { api } from "@/api/client"
import { unwrap } from "@/api/errors"
import { agentKeys } from "@/api/keys"
import { agentMentionsIn, agentToken, observerAgent } from "@/comments/mentions"
import { parseJson } from "@/lib/parse"
import { scopedKey } from "@/lib/scoped-storage"

import { deliveryGate, type GateInput, type ThreadAgent } from "./delivery"
import {
  commentDetailOf,
  responderGroups,
  responderOf,
  subjectParam,
  takesModel,
  type AgentListItem,
  type Responder,
} from "./responder"
import type { Subject } from "./send-plan"
import type { ResponderState } from "./use-responder"

const pageSize = 250
const stickyKey = "observebase-comment-agent"
const stickySchema = z.record(z.string(), z.string())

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
  picker: ResponderState
  token: string | null
  agentName: string | null
}

function commentAgentsQuery(subject: string | undefined) {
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

const listeners = new Set<() => void>()
let unsaved: string | null = null

function readRaw(): string | null {
  if (unsaved !== null) return unsaved
  const key = scopedKey(stickyKey)
  if (key === null) return null
  try {
    return localStorage.getItem(key)
  } catch {
    return null
  }
}

function stickyPicks(raw: string | null): Record<string, string> {
  return parseJson(stickySchema, raw, {})
}

function writeSticky(subject: string, agentId: string) {
  const raw = JSON.stringify({
    ...stickyPicks(readRaw()),
    [subject]: agentId,
  })
  const key = scopedKey(stickyKey)
  unsaved = raw
  if (key !== null) {
    try {
      localStorage.setItem(key, raw)
      unsaved = null
    } catch {
      unsaved = raw
    }
  }
  for (const listener of listeners) listener()
}

function useStickyPick(subject: string | undefined): string | undefined {
  const raw = useSyncExternalStore(subscribe, readRaw, () => null)
  return subject === undefined ? undefined : stickyPicks(raw)[subject]
}

function subscribe(listener: () => void) {
  listeners.add(listener)
  return () => listeners.delete(listener)
}

export function commentAgentToken(agent: AgentListItem): string | null {
  switch (agent.kind) {
    case "builtin":
      return agentToken(observerAgent)
    case "mcp":
      return agent.grant_id === null
        ? null
        : agentToken({ kind: "mcp", id: agent.grant_id, name: agent.name })
    case "service_account":
      return agent.service_account_id === null
        ? null
        : agentToken({
            kind: "service_account",
            id: agent.service_account_id,
            name: agent.name,
          })
    case "custom":
    case "a2a":
      return agentToken({ kind: "a2a", id: agent.id, name: agent.name })
  }
}

export function threadAgentIn(
  agents: readonly AgentListItem[],
  thread: ThreadSeed | null
): AgentListItem | null {
  const followed = thread?.agent ?? null
  if (followed === null || thread?.agentOff === true) return null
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
        case "a2a":
          return agent.kind === "a2a" && agent.id === followed.id
      }
    }) ?? null
  )
}

export function chosenCommentAgent(
  agents: readonly AgentListItem[],
  defaultId: string | null | undefined,
  ids: {
    picked: string | null
    seed: string | null
    sticky: string | undefined
  }
): AgentListItem | null {
  const byId = new Map<string | null | undefined, AgentListItem>(
    agents.map((agent) => [agent.id, agent])
  )
  return (
    byId.get(ids.picked) ??
    byId.get(ids.seed) ??
    byId.get(ids.sticky) ??
    byId.get(defaultId) ??
    agents[0] ??
    null
  )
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
    ticked: true,
    tickable: false,
    picker: { ...ask.picker, current: null },
  }
}

type Choices = { scope: string; wanted: boolean | null; picked: string | null }

function fresh(scope: string): Choices {
  return { scope, wanted: null, picked: null }
}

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
  thread: ThreadSeed | null,
  picked: string | null
) {
  const query = useQuery({
    ...commentAgentsQuery(subject),
    enabled: subject !== undefined && gate.canComment,
  })
  const sticky = useStickyPick(subject)
  const listed = query.data
  const agents = listed?.agents ?? []
  const defaultId = listed?.default_agent_id ?? null
  const seeded = threadAgentIn(agents, thread)
  return {
    state: stateOf(query),
    agents,
    defaultId,
    followsOther:
      listed !== undefined && asksAtFirst(thread, false) && seeded === null,
    chosen: chosenCommentAgent(agents, defaultId, {
      picked,
      seed: seeded?.id ?? null,
      sticky,
    }),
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
  const { principal } = useRouteContext({ from: "/_authed" })
  const scope = thread?.id ?? "new"
  const [own, setOwn] = useState(() => fresh(scope))
  const choices = own.scope === scope ? own : fresh(scope)
  const { state, agents, defaultId, followsOther, chosen, retry } =
    useCommentAgents(param, gate, thread, choices.picked)
  const current = chosen === null ? null : responderOf(chosen)
  const shown = state === "loading" || current !== null
  const tickable = state !== "failed" && shown && !asksBlocked(gate, current)
  const ticked =
    (choices.wanted ?? (startsTicked || asksAtFirst(thread, followsOther))) &&
    tickable
  return {
    state,
    shown,
    ticked,
    tickable,
    on: ticked && current !== null,
    waiting: ticked && state === "loading",
    setTicked: (wanted) => setOwn({ ...choices, wanted }),
    picker: {
      active: true,
      groups: responderGroups(agents, defaultId, commentDetailOf(principal.id)),
      current,
      choose: (agent) => {
        setOwn({ ...choices, picked: agent.id })
        if (param !== undefined) writeSticky(param, agent.id)
      },
      pick: null,
      resolving: false,
      failed: state === "failed",
      retry,
      locked: false,
      reset: () => undefined,
    },
    token: chosen === null ? null : commentAgentToken(chosen),
    agentName: current?.name ?? null,
  }
}
