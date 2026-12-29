import type { components } from "@/api/schema.gen"
import { versionChangesSearch } from "@/history/search"
import {
  chatPath,
  runPath,
  threadPath,
  dashboardPath,
  findingPath,
  folderPath,
  knowledgePath,
  observationPath,
  proposalPath,
} from "@/lib/links"
import { plainTitle } from "@/comments/plain-title"
import { isRecord } from "@/lib/parse"
import { actorText } from "@/lib/author"

export type InboxItem = components["schemas"]["InboxItem"]
export type InboxReason = NonNullable<InboxItem["reason"]>
type TargetKind = InboxItem["target"]["kind"]

export type ItemText = { actor: string; verb: string; object: string }
export type ItemGroup = {
  key: string
  label: string
  items: InboxItem[]
}

const kindWords: Record<TargetKind, string> = {
  dashboard: "a dashboard",
  annotation: "an annotation",
  finding: "an observation",
  saved_search: "a saved search",
  service: "a service",
  observation: "an observation",
  proposal: "a proposal",
  thread: "a thread",
  run: "a request",
  user: "a user",
  service_account: "a service account",
  webhook: "a webhook",
  mcp_client: "an agent connection",
  outbound_domain: "an outbound domain",
  grafana_connection: "a Grafana connection",
  datasource: "a datasource",
  public_link: "a public link",
  access_request: "an access request",
  datasource_access: "a datasource",
  custom_agent: "a custom agent",
  folder: "a folder",
  home_dashboard: "a home dashboard",
  knowledge: "a runbook or lesson",
  alert: "an alert",
  action_request: "an action request",
}

const reasonLabels: Record<InboxReason, string> = {
  proposal: "Proposal",
  requested_block: "Suggested block",
  suggested_change: "Suggested change",
  mention: "Mention",
  reply: "Reply",
  run_failed: "Run failed",
  repaired: "Repaired",
  proposal_closed: "Proposal closed",
  access_request: "Access request",
  datasource_access: "Read access",
  custom_agent_wake: "Agent wake",
  custom_agent_finding: "Agent finding",
  question: "Question",
}

function field(item: InboxItem, key: string): unknown {
  return item.data[key]
}

function textField(item: InboxItem, key: string): string | null {
  const value = field(item, key)
  return typeof value === "string" && value !== "" ? value : null
}

function countField(item: InboxItem, key: string): number | null {
  const value = field(item, key)
  return typeof value === "number" && Number.isInteger(value) && value > 0
    ? value
    : null
}

type ObjectRef = { kind: TargetKind; id: string }

function objectRef(item: InboxItem): ObjectRef | null {
  const value = field(item, "object")
  if (!isRecord(value)) return null
  const { kind, id } = value
  if (typeof kind !== "string" || typeof id !== "string") return null
  return isTargetKind(kind) ? { kind, id } : null
}

function isTargetKind(kind: string): kind is TargetKind {
  return Object.hasOwn(kindWords, kind)
}

function titleOf(item: InboxItem): string | null {
  return item.target_title === null || item.target_title === ""
    ? null
    : plainTitle(item.target_title)
}

function answeredByRun(actor: InboxItem["actor"]): boolean {
  return actor.run_id !== null && actor.agent?.kind !== "mcp"
}

function repliedText(item: InboxItem): ItemText {
  if (item.question !== null) {
    return {
      actor: item.actor.label,
      verb: "answered",
      object: `"${item.question}"`,
    }
  }
  if (answeredByRun(item.actor)) {
    return {
      actor: item.actor.label,
      verb: "answered on",
      object: threadObject(item),
    }
  }
  return {
    actor: actorText(item.actor),
    verb: "replied on",
    object: threadObject(item),
  }
}

function threadObject(item: InboxItem): string {
  return titleOf(item) ?? kindWords[objectRef(item)?.kind ?? item.target.kind]
}

export function itemHint(item: InboxItem): string | null {
  if (!inGeneral(item)) return null
  const where = item.actor.kind === "service_account" ? "API keys" : "Users"
  return `General is open to everyone by role and has no list to change. Raise ${item.actor.name}'s role on ${where}, or move it to a folder first.`
}

type WakeParts = { name: string; reason: string | null; summary: string }

function wakeParts(item: InboxItem): WakeParts | null {
  const name = textField(item, "name")
  const text = textField(item, "text")
  if (name === null || text === null) return null
  if (item.type === "custom_agent.woke") {
    const lead = `Woke ${name}: `
    return text.startsWith(lead)
      ? { name, reason: null, summary: text.slice(lead.length) }
      : null
  }
  const lead = `Did not wake ${name} (`
  if (!text.startsWith(lead)) return null
  const rest = text.slice(lead.length)
  const end = rest.indexOf("): ")
  return end < 0
    ? null
    : { name, reason: rest.slice(0, end), summary: rest.slice(end + 3) }
}

function wakeText(item: InboxItem): ItemText | null {
  const parts = wakeParts(item)
  if (parts === null) return null
  return parts.reason === null
    ? { actor: "", verb: "Woke", object: parts.name }
    : {
        actor: "",
        verb: "Did not wake",
        object: `${parts.name} (${parts.reason})`,
      }
}

export function itemExcerpt(item: InboxItem): string | null {
  const summary =
    item.reason === "custom_agent_wake" ? wakeParts(item)?.summary : undefined
  if (summary !== undefined) return summary
  if (item.excerpt === null || item.excerpt === "") return null
  if (item.reason !== "run_failed") return item.excerpt
  return item.excerpt.charAt(0).toUpperCase() + item.excerpt.slice(1)
}

function fallbackVerb(type: string): string {
  const action = type.slice(type.indexOf(".") + 1)
  return action.replace(/_/g, " ")
}

function repairedText(item: InboxItem): ItemText {
  const title = textField(item, "dashboard_title")
  const panels = countField(item, "panels_repaired")
  if (title !== null && panels !== null) {
    return {
      actor: actorText(item.actor),
      verb: `repaired ${panels} ${panels === 1 ? "panel" : "panels"} on`,
      object: title,
    }
  }
  const version = countField(item, "result_version")
  return {
    actor: "",
    verb: "Your repair saved",
    object: version === null ? "a version" : `version ${version}`,
  }
}

function closedProposalText(item: InboxItem): ItemText {
  const merged = item.type === "proposal.merged"
  const title = textField(item, "title") ?? titleOf(item) ?? "a proposal"
  const version = countField(item, "version")
  return {
    actor: actorText(item.actor),
    verb: merged ? "merged your proposal" : "discarded your proposal",
    object:
      merged && version !== null ? `${title} as version ${version}` : title,
  }
}

function runObject(item: InboxItem): string {
  const title = titleOf(item)
  if (item.question === null) return title ?? kindWords[item.target.kind]
  return title === null ? item.question : `${title}: ${item.question}`
}

function fallbackWakeText(item: InboxItem): ItemText {
  return {
    actor: "",
    verb: item.type === "custom_agent.woke" ? "Woke" : "Did not wake",
    object: textField(item, "name") ?? "a custom agent",
  }
}

export function itemText(item: InboxItem): ItemText {
  const actor = actorText(item.actor)
  if (item.type === "run.succeeded" && item.reason === "repaired") {
    return repairedText(item)
  }
  switch (item.type) {
    case "proposal.opened": {
      const title = textField(item, "title") ?? titleOf(item)
      return title === null
        ? { actor, verb: "proposed a change to", object: "a dashboard" }
        : { actor, verb: "proposed", object: title }
    }
    case "observation.block_added":
      return {
        actor,
        verb:
          field(item, "state") === "requested"
            ? "suggested a block on"
            : "added a block to",
        object: textField(item, "title") ?? titleOf(item) ?? "an observation",
      }
    case "proposal.merged":
    case "proposal.discarded":
      return closedProposalText(item)
    case "thread.mentioned":
      return { actor, verb: "mentioned you on", object: threadObject(item) }
    case "thread.replied":
      return repliedText(item)
    case "access_request.opened":
      return {
        actor,
        verb: "asked for comment access to",
        object:
          textField(item, "title") ??
          titleOf(item) ??
          kindWords[objectRef(item)?.kind ?? "dashboard"],
      }
    case "datasource_access.requested":
      return {
        actor,
        verb: "asked for read access to",
        object: titleOf(item) ?? "a datasource",
      }
    case "custom_agent.woke":
    case "custom_agent.wake_refused":
      return wakeText(item) ?? fallbackWakeText(item)
    case "custom_agent.found":
      return {
        actor: "",
        verb: "Finding from",
        object: textField(item, "name") ?? "a custom agent",
      }
    case "custom_agent.created":
    case "custom_agent.updated":
    case "custom_agent.paused":
    case "custom_agent.resumed":
      return {
        actor,
        verb: fallbackVerb(item.type),
        object: textField(item, "name") ?? "a custom agent",
      }
    case "run.failed":
      return {
        actor: "",
        verb: "Your run failed on",
        object: runObject(item),
      }
    case "run.input_requested":
      return {
        actor: item.actor.label,
        verb: "asked you about",
        object: runObject(item),
      }
    default:
      return {
        actor,
        verb: fallbackVerb(item.type),
        object:
          textField(item, "title") ??
          titleOf(item) ??
          kindWords[item.target.kind],
      }
  }
}

export type ItemLink = {
  to: string
  search?:
    | { thread: string }
    | { from?: number; to: number }
    | { share: "1" }
    | { settings: "1" }
}

function page(to: string): ItemLink {
  return { to }
}

function runLink(item: InboxItem): ItemLink {
  if (item.chat_id === null) return page(runPath(item.target.id))
  return page(
    item.thread_id === null
      ? chatPath(item.chat_id)
      : threadPath(item.chat_id, item.thread_id)
  )
}

function threadLink(item: InboxItem): ItemLink | null {
  const ref = objectRef(item)
  if (ref === null) return null
  const onThread = (to: string): ItemLink => ({
    to,
    search: { thread: item.target.id },
  })
  switch (ref.kind) {
    case "dashboard":
      return onThread(dashboardPath(ref.id))
    case "observation":
      return onThread(observationPath(ref.id))
    case "proposal":
      return onThread(proposalPath(ref.id))
    case "annotation":
      return item.dashboard_id === null
        ? null
        : page(dashboardPath(item.dashboard_id))
    default:
      return null
  }
}

export function inGeneral(item: InboxItem): boolean {
  return field(item, "general") === true
}

function accessRequestLink(item: InboxItem): ItemLink | null {
  if (inGeneral(item)) {
    return { to: item.actor.kind === "service_account" ? "/keys" : "/users" }
  }
  const ref = objectRef(item)
  if (ref?.kind === "dashboard") {
    return { to: dashboardPath(ref.id), search: { share: "1" } }
  }
  return item.folder_id === null
    ? null
    : { to: folderPath(item.folder_id), search: { settings: "1" } }
}

function repairedLink(item: InboxItem): ItemLink | null {
  if (item.dashboard_id === null) return null
  const version = countField(item, "result_version")
  if (version === null) return page(dashboardPath(item.dashboard_id))
  return {
    to: `${dashboardPath(item.dashboard_id)}/versions`,
    search: versionChangesSearch(version),
  }
}

export function itemLink(item: InboxItem): ItemLink | null {
  if (item.type === "run.succeeded" && item.reason === "repaired") {
    return repairedLink(item)
  }
  const { kind, id } = item.target
  if (item.type === "finding.created") return page(findingPath(id))
  switch (kind) {
    case "proposal":
      return page(proposalPath(id))
    case "observation":
      return page(observationPath(id))
    case "knowledge":
      return page(knowledgePath(id))
    case "run":
      return runLink(item)
    case "finding":
      return page(findingPath(id))
    case "folder":
      return page(folderPath(id))
    case "home_dashboard":
      return page(dashboardPath(id))
    case "dashboard":
      return page(dashboardPath(id, textField(item, "title") ?? undefined))
    case "thread":
      return threadLink(item)
    case "access_request":
      return accessRequestLink(item)
    case "datasource_access":
      return page("/datasources")
    case "custom_agent":
      return page(`/agents/custom/${id}`)
    case "alert":
      return page(`/alerts/${id}`)
    case "annotation":
      return item.dashboard_id === null
        ? null
        : page(dashboardPath(item.dashboard_id))
    default:
      return null
  }
}

export function reasonLabel(reason: InboxReason): string {
  return reasonLabels[reason]
}

export function groupItems(items: readonly InboxItem[]): ItemGroup[] {
  const needs = items.filter((item) => item.reason !== null)
  const rest = items.filter((item) => item.reason === null)
  const groups: ItemGroup[] = [
    { key: "needs", label: "Needs you", items: needs },
    { key: "activity", label: "Other activity", items: rest },
  ]
  return groups.filter((group) => group.items.length > 0)
}

function observationOf(item: InboxItem): string | null {
  if (item.target.kind === "observation") return item.target.id
  const ref = objectRef(item)
  return item.target.kind === "thread" && ref?.kind === "observation"
    ? ref.id
    : null
}

export function unreadObservationIds(items: readonly InboxItem[]): Set<string> {
  const ids = new Set<string>()
  for (const item of items) {
    const id = item.unread ? observationOf(item) : null
    if (id !== null) ids.add(id)
  }
  return ids
}
