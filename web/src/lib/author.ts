import type { components } from "@/api/schema.gen"
import { upperFirst } from "@/lib/text"
import { initials } from "@/shell/initials"

export type Actor = components["schemas"]["Actor"]

type AuthorMarkKind =
  | "person"
  | "observebase-agent"
  | "custom-agent"
  | "client-agent"
  | "claude-agent"
  | "key-agent"
  | "a2a-agent"
  | "alert-rule"

export type UserTint = 1 | 2 | 3 | 4 | 5 | 6

export type AuthorMarkModel = {
  kind: AuthorMarkKind
  text: string
  tint: UserTint | null
}

const userTints: readonly UserTint[] = [1, 2, 3, 4, 5, 6]

export function userTint(id: string): UserTint {
  let sum = 0
  for (let i = 0; i < id.length; i++) sum += id.charCodeAt(i)
  return userTints[sum % userTints.length] ?? 1
}

export const observebaseAgentMark: AuthorMarkModel = {
  kind: "observebase-agent",
  text: "",
  tint: null,
}

export function isChatAgentMark({ kind }: AuthorMarkModel): boolean {
  return kind === "observebase-agent" || kind === "custom-agent"
}

export function clientMark(
  client: string,
  tint: UserTint | null
): AuthorMarkModel {
  return {
    kind: /^claude\b/i.test(client) ? "claude-agent" : "client-agent",
    text: initials(client),
    tint,
  }
}

export function customAgentMark(name: string): AuthorMarkModel {
  return { kind: "custom-agent", text: initials(name), tint: null }
}

export function keyAgentMark(name: string): AuthorMarkModel {
  return { kind: "key-agent", text: initials(name), tint: null }
}

export function a2aAgentMark(name: string): AuthorMarkModel {
  return { kind: "a2a-agent", text: initials(name), tint: null }
}

export function markOfAuthor(
  author: Pick<Actor, "kind" | "id" | "name">
): AuthorMarkModel {
  if (author.kind === "service_account") return keyAgentMark(author.name)
  if (author.kind === "agent") {
    return author.name === "Observer"
      ? observebaseAgentMark
      : customAgentMark(author.name)
  }
  if (author.kind === "alert_rule")
    return { kind: "alert-rule", text: initials(author.name), tint: null }
  return {
    kind: "person",
    text: initials(author.name),
    tint: userTint(author.id),
  }
}

export function isObserverActor(
  actor: Pick<Actor, "run_id"> & Partial<Pick<Actor, "agent">>
): boolean {
  const kind = actor.agent?.kind
  return kind === undefined ? actor.run_id !== null : kind === "builtin"
}

function isUserThroughClient(
  actor: Pick<Actor, "run_id"> & Partial<Pick<Actor, "agent">>
): boolean {
  return actor.run_id === null && actor.agent?.kind === "mcp"
}

export function markOf(
  actor: Pick<Actor, "kind" | "id" | "name" | "origin" | "client" | "run_id"> &
    Partial<Pick<Actor, "agent">>
): AuthorMarkModel {
  if (isUserThroughClient(actor)) return markOfAuthor(actor)
  const { agent } = actor
  switch (agent?.kind) {
    case "builtin":
      return observebaseAgentMark
    case "custom":
      return customAgentMark(agent.name)
    case "service_account":
      return keyAgentMark(agent.name)
    case "a2a":
      return a2aAgentMark(agent.name)
    case "mcp":
      return clientMark(agent.name, userTint(actor.id))
    default:
      break
  }
  if (actor.run_id !== null) return observebaseAgentMark
  return markOfAuthor(actor)
}

type Acting = Pick<Actor, "acting_for" | "agent" | "run_id">

function actingPhrase(actor: Acting): string | null {
  const { agent } = actor
  if (agent === null) return null
  const user = actor.acting_for?.name ?? null
  switch (agent.kind) {
    case "builtin":
      return user === null ? null : `asked by ${user}`
    case "custom": {
      const what =
        agent.deleted === true ? "deleted custom agent" : "custom agent"
      return user === null ? what : `${user}'s ${what}`
    }
    case "service_account":
      return "service account"
    case "a2a":
      return agent.deleted === true ? "deleted A2A agent" : "A2A agent"
    case "mcp":
      if (actor.run_id === null) return `via ${agent.client ?? agent.name}`
      return user === null ? "connected agent" : `${user}'s agent`
  }
}

export function actingLine(actor: Acting): string | null {
  const phrase = actingPhrase(actor)
  return phrase === null ? null : upperFirst(phrase)
}

export function actorText(actor: Acting & Pick<Actor, "label">): string {
  const phrase = actingPhrase(actor)
  return phrase === null ? actor.label : `${actor.label}, ${phrase}`
}

type NamedParty = {
  kind: "user" | "service_account" | "agent"
  id: string
  name: string
}

const observerName = "Observer"

export function namedAgentMark(name: string): AuthorMarkModel {
  return name === observerName ? observebaseAgentMark : customAgentMark(name)
}

export function markOfParty(party: NamedParty): AuthorMarkModel {
  switch (party.kind) {
    case "agent":
      return namedAgentMark(party.name)
    case "service_account":
      return keyAgentMark(party.name)
    case "user":
      return markOfAuthor({ kind: "user", id: party.id, name: party.name })
  }
}

export type Participant = components["schemas"]["Participant"]

export function markOfParticipant(participant: Participant): AuthorMarkModel {
  const tint = userTint(participant.id ?? participant.name)
  switch (participant.agent_kind) {
    case "builtin":
      return observebaseAgentMark
    case "custom":
      return customAgentMark(participant.name)
    case "service_account":
      return keyAgentMark(participant.name)
    case "a2a":
      return a2aAgentMark(participant.name)
    case "mcp":
      return clientMark(participant.client ?? participant.name, tint)
    case null:
      break
  }
  switch (participant.kind) {
    case "agent":
      return customAgentMark(participant.name)
    case "service_account":
      return keyAgentMark(participant.name)
    case "user":
      return { kind: "person", text: initials(participant.name), tint }
  }
}
