import { agentMentionsIn, mentionSegments } from "@/comments/mentions"
import { noModelText } from "@/lib/copy"

export type Delivery = {
  to: "agent" | "everyone"
  visibleTo: "everyone" | "me"
}

export type ThreadAgent = {
  kind: "builtin" | "mcp" | "service_account" | "a2a" | "custom"
  id: string | null
  asking?: boolean
}

export type Place =
  | {
      kind: "chat"
      chatId: string | null
      threadId?: string
      asking?: { name: string }
      ownChatWith?: string
    }
  | {
      kind: "thread"
      threadId: string | null
      agent: ThreadAgent | null
      agentOff: boolean
    }
  | { kind: "canvas"; tool: "comment" }
  | { kind: "canvas"; tool: "ask"; chatId: string | null }
  | { kind: "studio" }

export type Store = "thread" | "chat"

export function threadPlace(
  threadId: string | null,
  thread?: { agent: ThreadAgent | null; agent_off: boolean } | null
): Place {
  return {
    kind: "thread",
    threadId,
    agent: thread?.agent ?? null,
    agentOff: thread?.agent_off ?? false,
  }
}

function mentionsUser(body: string): boolean {
  return mentionSegments(body).some(
    (segment) => segment.kind === "mention" && segment.ref.kind === "user"
  )
}

function threadRecipient(
  place: Extract<Place, { kind: "thread" }>,
  body: string
): Delivery["to"] {
  if (agentMentionsIn(body) > 0) return "agent"
  if (mentionsUser(body)) return "everyone"
  return place.agent !== null && !place.agentOff ? "agent" : "everyone"
}

export function placeAsks(place: Place): boolean {
  switch (place.kind) {
    case "thread":
      return place.agent?.asking === true
    case "chat":
      return place.asking !== undefined
    case "canvas":
    case "studio":
      return false
  }
}

export function askedAgentName(place: Place): string | null {
  return place.kind === "chat" ? (place.asking?.name ?? null) : null
}

export function defaultDelivery(place: Place, body: string): Delivery {
  switch (place.kind) {
    case "chat":
    case "studio":
      return { to: "agent", visibleTo: "me" }
    case "thread":
      return { to: threadRecipient(place, body), visibleTo: "everyone" }
    case "canvas":
      return place.tool === "ask"
        ? { to: "agent", visibleTo: "me" }
        : {
            to: agentMentionsIn(body) > 0 ? "agent" : "everyone",
            visibleTo: "everyone",
          }
  }
}

export function storeOf(delivery: Delivery): Store | null {
  if (delivery.visibleTo === "everyone") return "thread"
  return delivery.to === "agent" ? "chat" : null
}

export function flips(place: Place): { to: boolean } {
  switch (place.kind) {
    case "chat":
    case "studio":
      return { to: false }
    case "thread":
      return { to: true }
    case "canvas":
      return { to: place.tool === "comment" }
  }
}

export type AgentGate =
  | { kind: "hidden" }
  | { kind: "allowed" }
  | { kind: "no-model" }
  | { kind: "blocked"; reason: string }
  | { kind: "hold" }
  | { kind: "unreachable" }

export type AgentLoad = "loading" | "ready" | "failed"

export type AgentQueryState = {
  data: { available: boolean } | undefined
  status: "pending" | "error" | "success"
  fetchStatus: "fetching" | "paused" | "idle"
}

export function agentLoadOf(state: AgentQueryState): AgentLoad {
  if (state.data !== undefined) return "ready"
  if (state.fetchStatus === "paused") return "failed"
  if (state.status === "pending" || state.fetchStatus === "fetching") {
    return "loading"
  }
  return "failed"
}

export type GateInput = {
  canComment: boolean
  agentAvailable: boolean | undefined
  agentLoad?: AgentLoad
  pinned: boolean
  layoutEditing: boolean
}

export const ungated: GateInput = {
  canComment: true,
  agentAvailable: undefined,
  pinned: false,
  layoutEditing: false,
}

export const pinnedText =
  "You are viewing an older version. Open the latest version to send this to the agent."
export const layoutEditingText =
  "Finish editing the layout to send this to the agent."

export function deliveryGate(input: GateInput, delivery: Delivery): AgentGate {
  if (!input.canComment) return { kind: "hidden" }
  if (delivery.to === "everyone") return { kind: "allowed" }
  if (input.agentAvailable === false) return { kind: "no-model" }
  if (input.pinned) return { kind: "blocked", reason: pinnedText }
  if (input.layoutEditing) return { kind: "blocked", reason: layoutEditingText }
  if (input.agentLoad === "loading") return { kind: "hold" }
  if (input.agentLoad === "failed") return { kind: "unreachable" }
  return { kind: "allowed" }
}

export const noModelReviseText = `${noModelText}, so the agent cannot make this change.`

export function reviseBlock(
  gate: AgentGate,
  builtinAgent: boolean
): string | null {
  switch (gate.kind) {
    case "blocked":
      return gate.reason
    case "no-model":
      return builtinAgent ? noModelReviseText : null
    default:
      return null
  }
}
