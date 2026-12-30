import type { components } from "@/api/schema.gen"
import { isOneOf } from "@/lib/parse"

type Mention = components["schemas"]["Mention"]

type MentionRef = Pick<Mention, "kind" | "id">

export type MentionSegment =
  | { kind: "text"; text: string }
  | { kind: "mention"; ref: MentionRef; name: string; raw: string }

export type MentionUser = { id: string; name: string; email?: string }

export type MentionAgent = {
  kind: "observer" | "custom" | "mcp" | "service_account" | "a2a"
  id: string
  name: string
}

export type MentionOption = {
  value: string
  label: string
  token: string
  agent: boolean
  hint: string | null
}

export type MentionPick = { display: string; token: string }

export const observerAgent: MentionAgent = {
  kind: "observer",
  id: "",
  name: "Observer",
}

const observerId = "observer"
const observerHandle = `@${observerId}`
const agentMention: MentionRef = { kind: "agent", id: observerId }

const uuid =
  "[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}"
const handleRune = "[\\p{L}\\p{Nd}_-]"
const linkedKinds = ["user", "mcp", "service_account", "agent"] as const

const mentionPattern = new RegExp(
  `@\\[([^\\]\\n]*)\\]\\((${linkedKinds.join("|")}):(${uuid})\\)|(?<!${handleRune})@${observerId}(?!${handleRune})`,
  "gu"
)

export function mentionSegments(body: string): MentionSegment[] {
  const segments: MentionSegment[] = []
  let from = 0
  for (const match of body.matchAll(mentionPattern)) {
    if (match.index > from) {
      segments.push({ kind: "text", text: body.slice(from, match.index) })
    }
    const [raw, name, kind, id] = match
    segments.push(
      id !== undefined && name !== undefined && isOneOf(linkedKinds, kind)
        ? {
            kind: "mention",
            ref: { kind: kind === "agent" ? "a2a" : kind, id },
            name,
            raw,
          }
        : { kind: "mention", ref: agentMention, name: observerId, raw }
    )
    from = match.index + raw.length
  }
  if (from < body.length)
    segments.push({ kind: "text", text: body.slice(from) })
  return segments
}

function tokenName(name: string, fallback: string): string {
  const cleaned = name.replace(/[[\]\n\r]/g, "").trim()
  return cleaned === "" ? fallback : cleaned
}

export function mentionToken(user: MentionUser): string {
  return `@[${tokenName(user.name, "user")}](user:${user.id})`
}

export function agentToken(agent: MentionAgent): string {
  if (agent.kind === "observer") return observerHandle
  const linked =
    agent.kind === "a2a" || agent.kind === "custom" ? "agent" : agent.kind
  return `@[${tokenName(agent.name, "agent")}](${linked}:${agent.id})`
}

const agentHints: Record<MentionAgent["kind"], string> = {
  observer: observerHandle,
  custom: "Custom agent",
  mcp: "Your agent",
  service_account: "Service account",
  a2a: "A2A agent",
}

function agentOption(agent: MentionAgent): MentionOption {
  return {
    value:
      agent.kind === "observer"
        ? `agent:${observerId}`
        : `${agent.kind}:${agent.id}`,
    label: agent.name,
    token: agentToken(agent),
    agent: true,
    hint: agentHints[agent.kind],
  }
}

export function mentionedAgents(body: string): { key: string; name: string }[] {
  const found = new Map<string, string>()
  for (const segment of mentionSegments(body)) {
    if (segment.kind !== "mention" || segment.ref.kind === "user") continue
    const key = `${segment.ref.kind}:${segment.ref.id.toLowerCase()}`
    if (found.has(key)) continue
    found.set(
      key,
      segment.ref.kind === "agent" ? observerAgent.name : segment.name
    )
  }
  return [...found].map(([key, name]) => ({ key, name }))
}

export function agentMentionsIn(body: string): number {
  return mentionedAgents(body).length
}

export function mentionOptions(
  users: readonly MentionUser[],
  agents: readonly MentionAgent[]
): MentionOption[] {
  const offered = new Map<string, MentionOption>()
  for (const agent of agents) {
    const option = agentOption(agent)
    offered.set(option.value, option)
  }
  return [...offered.values(), ...usersOptions(users)]
}

export function usersOptions(users: readonly MentionUser[]): MentionOption[] {
  return users.map((user) => ({
    value: `user:${user.id}`,
    label: user.name === "" ? "Unnamed" : user.name,
    token: mentionToken(user),
    agent: false,
    hint: user.email ?? null,
  }))
}

export function matchingOptions(
  options: readonly MentionOption[],
  term: string
): MentionOption[] {
  const needle = term.trim().toLowerCase()
  if (needle === "") return [...options]
  return options.filter((option) => option.label.toLowerCase().includes(needle))
}

export function mentionTriggerAt(value: string, caret: number): number | null {
  if (caret < 1 || value[caret - 1] !== "@") return null
  const before = value[caret - 2]
  return before === undefined || /\s/.test(before) ? caret - 1 : null
}

const typedQuery = /^\S*$/

export function typedMentionEnd(
  value: string,
  trigger: number,
  caret: number
): number {
  const afterAt = trigger + 1
  return caret > afterAt && typedQuery.test(value.slice(afterAt, caret))
    ? caret
    : afterAt
}

export type InlineMentionStep = { open: true; query: string } | { open: false }

export function inlineMentionStep(input: {
  value: string
  trigger: number
  caret: number
  matching: number
  searching: boolean
}): InlineMentionStep {
  const { value, trigger, caret } = input
  if (value[trigger] !== "@" || caret <= trigger) return { open: false }
  const query = value.slice(trigger + 1, caret)
  if (/\s/.test(query)) return { open: false }
  if (query !== "" && input.matching === 0 && !input.searching) {
    return { open: false }
  }
  return { open: true, query }
}

export type InlineKeyStep =
  | { kind: "pass" }
  | { kind: "close" }
  | { kind: "hold" }
  | { kind: "move"; index: number }
  | { kind: "pick"; index: number }

export function inlineKeyStep(input: {
  key: string
  active: number
  count: number
  modified?: boolean
  searching?: boolean
}): InlineKeyStep {
  const { key, active, count, modified = false, searching = false } = input
  if (key === "Escape") return { kind: "close" }
  if (key === "Enter" && modified) return { kind: "pass" }
  if (count === 0) {
    return key === "Enter" && searching ? { kind: "hold" } : { kind: "pass" }
  }
  if (key === "ArrowDown") return { kind: "move", index: (active + 1) % count }
  if (key === "ArrowUp") {
    return { kind: "move", index: active <= 0 ? count - 1 : active - 1 }
  }
  if (key === "Enter") {
    return active >= 0 && active < count
      ? { kind: "pick", index: active }
      : { kind: "hold" }
  }
  return { kind: "pass" }
}

export function insertMention(
  value: string,
  start: number,
  end: number,
  token: string
): { value: string; caret: number } {
  const before = value.slice(0, start)
  const after = value.slice(end)
  const lead = before === "" || /\s$/.test(before) ? "" : " "
  const trail = /^\s/.test(after) ? "" : " "
  const inserted = `${lead}${token}${trail}`
  return {
    value: `${before}${inserted}${after}`,
    caret: before.length + inserted.length,
  }
}

export function threadParticipants(
  authors: readonly { kind: string; id: string; name: string }[]
): MentionUser[] {
  const users = new Map<string, MentionUser>()
  for (const author of authors) {
    if (author.kind !== "user" || users.has(author.id)) continue
    users.set(author.id, { id: author.id, name: author.name })
  }
  return [...users.values()]
}

export function mentionName(
  segment: Extract<MentionSegment, { kind: "mention" }>,
  recorded: readonly Mention[]
): string | null {
  const { ref } = segment
  const found = recorded.find(
    (mention) =>
      mention.id === ref.id &&
      (mention.kind === ref.kind ||
        (ref.kind === "a2a" && mention.kind === "custom"))
  )
  if (ref.kind === "agent") {
    return found === undefined ? null : segment.raw.slice(1)
  }
  return found?.name ?? (ref.kind === "user" ? null : segment.name)
}

const nameRune = "[\\p{L}\\p{Nd}_-]"

function escapePattern(text: string): string {
  return text.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")
}

export function toWire(text: string, picks: readonly MentionPick[]): string {
  const used = picks
    .filter((pick) => text.includes(pick.display))
    .sort((a, b) => b.display.length - a.display.length)
  if (used.length === 0) return text
  const tokens = new Map(used.map((pick) => [pick.display, pick.token]))
  const pattern = new RegExp(
    `(?<!${nameRune})(${used.map((pick) => escapePattern(pick.display)).join("|")})(?!${nameRune})`,
    "gu"
  )
  return text.replace(pattern, (shown) => tokens.get(shown) ?? shown)
}

export function toDisplay(wire: string): {
  text: string
  picks: MentionPick[]
} {
  const picks: MentionPick[] = []
  let text = ""
  for (const segment of mentionSegments(wire)) {
    if (segment.kind === "text" || segment.ref.kind === "agent") {
      text += segment.kind === "text" ? segment.text : segment.raw
      continue
    }
    const added = addPick(picks, segment.name, segment.raw)
    picks.splice(0, picks.length, ...added.picks)
    text += added.display
  }
  return { text, picks }
}

export function addPick(
  picks: readonly MentionPick[],
  name: string,
  token: string
): { picks: MentionPick[]; display: string } {
  const existing = picks.find((pick) => pick.token === token)
  if (existing !== undefined)
    return { picks: [...picks], display: existing.display }
  const base = `@${tokenName(name, "user")}`
  let display = base
  for (let n = 2; picks.some((pick) => pick.display === display); n += 1) {
    display = `${base} ${n}`
  }
  return { picks: [...picks, { display, token }], display }
}
