import { ApiError } from "@/api/errors"
import type { components } from "@/api/schema.gen"
import {
  a2aAgentMark,
  clientMark,
  keyAgentMark,
  observebaseAgentMark,
  userTint,
  customAgentMark,
  type AuthorMarkModel,
} from "@/lib/author"
import { upperFirst } from "@/lib/text"

import type { Place } from "./delivery"

export type AgentListItem = components["schemas"]["AgentListItem"]
export type AgentRef = components["schemas"]["AgentRef"]
type AgentKind = AgentRef["kind"]

export type Responder = {
  kind: AgentKind
  id: string | null
  name: string
  ownerId: string | null
}

type ResponderOption = {
  agent: AgentListItem
  isDefault: boolean
  detail: string
}

export type ResponderGroup = {
  kind: AgentKind
  label: string
  options: ResponderOption[]
}

const groupLabels: Record<AgentKind, string> = {
  builtin: "Built in",
  custom: "Custom agents",
  mcp: "Your connected agents",
  service_account: "Service accounts that take runs",
  a2a: "A2A agents",
}

const groupOrder: readonly AgentKind[] = [
  "builtin",
  "custom",
  "mcp",
  "service_account",
  "a2a",
]

export const observerResponder: Responder = {
  kind: "builtin",
  id: null,
  name: "Observer",
  ownerId: null,
}

const dayMonth = new Intl.DateTimeFormat("en-GB", {
  day: "numeric",
  month: "short",
})

function detailOf(agent: AgentListItem, isDefault: boolean): string {
  if (isDefault) return "Default"
  switch (agent.kind) {
    case "mcp":
      return agent.connected_at === null
        ? ""
        : `Connected ${dayMonth.format(new Date(agent.connected_at))}`
    case "service_account":
      return agent.role === null ? "" : upperFirst(agent.role)
    case "a2a": {
      const role = agent.role === null ? "" : upperFirst(agent.role)
      return agent.write_mode === "propose" && role !== ""
        ? `${role}, proposes`
        : role
    }
    default:
      return ""
  }
}

export function commentDetailOf(
  viewerId: string
): (agent: AgentListItem, isDefault: boolean) => string {
  return (agent, isDefault) => {
    if (isDefault) return "Default"
    if (agent.kind === "custom" && agent.owner?.id === viewerId) return "Yours"
    if (agent.kind === "a2a" && agent.write_mode === "propose") {
      return "Proposes only"
    }
    return detailOf(agent, isDefault)
  }
}

export function responderGroups(
  agents: readonly AgentListItem[],
  defaultId: string | null,
  detail: (agent: AgentListItem, isDefault: boolean) => string = detailOf
): ResponderGroup[] {
  return groupOrder.flatMap((kind) => {
    const options = agents
      .filter((agent) => agent.kind === kind)
      .map((agent) => {
        const isDefault = agent.id === defaultId
        return { agent, isDefault, detail: detail(agent, isDefault) }
      })
    return options.length === 0
      ? []
      : [{ kind, label: groupLabels[kind], options }]
  })
}

export function responderOf(agent: AgentListItem): Responder {
  return {
    kind: agent.kind,
    id: agent.id,
    name: agent.name,
    ownerId: agent.owner?.id ?? null,
  }
}

export function markOfResponder(responder: Responder): AuthorMarkModel {
  switch (responder.kind) {
    case "builtin":
      return observebaseAgentMark
    case "custom":
      return customAgentMark(responder.name)
    case "mcp":
      return clientMark(
        responder.name,
        responder.ownerId === null ? null : userTint(responder.ownerId)
      )
    case "service_account":
      return keyAgentMark(responder.name)
    case "a2a":
      return a2aAgentMark(responder.name)
  }
}

export function takesModel(responder: Responder | null): boolean {
  return responder?.kind === "builtin" || responder?.kind === "custom"
}

export function answersOutside(responder: Responder | null): boolean {
  return (
    responder !== null &&
    responder.kind !== "builtin" &&
    responder.kind !== "custom"
  )
}

export function refOf(responder: Responder): AgentRef | null {
  return responder.id === null
    ? null
    : { kind: responder.kind, id: responder.id }
}

export function landingLabel(place: Place): string | null {
  switch (place.kind) {
    case "chat":
    case "studio":
      return null
    case "thread":
      return place.threadId === null ? "In a new thread" : null
    case "canvas":
      if (place.tool === "comment") return "In a new thread"
      return place.chatId === null ? "In a new chat" : "In this chat"
  }
}

export function choosesResponder(place: Place): boolean {
  return (
    place.kind === "chat" || (place.kind === "canvas" && place.tool === "ask")
  )
}

export function placeholderFor(
  responder: Responder | null,
  place: Place,
  locked: boolean
): string | null {
  const ownChat =
    locked && place.kind === "chat" && place.threadId === undefined
  return responder !== null && (ownChat || answersOutside(responder))
    ? `Message ${responder.name}`
    : null
}

export type Delivered = components["schemas"]["ChatPosted"]["delivery"]

export type DeliveryOutcome = {
  delivery: "waits_for_agent" | "no_run"
  agentName: string
  runId: string | null
}

export function deliveryOutcome(
  delivery: Delivered | undefined,
  agentName: string,
  runId: string | null
): DeliveryOutcome | null {
  if (delivery !== "waits_for_agent" && delivery !== "no_run") return null
  return { delivery, agentName, runId }
}

export const savedWithoutRunText = "Saved without a run"

const refusalTexts: Record<string, string> = {
  agent_not_supported: "That agent cannot answer here.",
  responder_not_allowed: "You cannot choose that agent here.",
  field_not_allowed: "That cannot be sent in this chat.",
}

export function refusalText(error: unknown): string | null {
  if (!(error instanceof ApiError) || error.status !== 422) return null
  return refusalTexts[error.code] ?? null
}

export function waitingText(agentName: string): string {
  return `Waiting for ${agentName} to pick this up.`
}

export function subjectParam(
  subject: { kind: string; id: string } | null
): string | undefined {
  if (subject === null) return "home"
  switch (subject.kind) {
    case "dashboard":
    case "observation":
    case "proposal":
      return `${subject.kind}:${subject.id}`
    default:
      return undefined
  }
}
