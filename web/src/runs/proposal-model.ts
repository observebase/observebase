import type { components } from "@/api/schema.gen"
import {
  groupChanges,
  panelTitles,
  type GroupedChange,
} from "@/history/diff-groups"
import { slugOf } from "@/lib/links"
import { isRecord } from "@/lib/parse"

type Proposal = components["schemas"]["Proposal"]
type PanelChange = components["schemas"]["ProposalPanelChange"]
type PanelCounts = components["schemas"]["ProposalPanelCounts"]

function plural(count: number, noun: string): string {
  return `${count} ${noun}${count === 1 ? "" : "s"}`
}

export function panelCountParts(
  counts: PanelCounts
): { kind: keyof PanelCounts; text: string }[] {
  const kinds = ["added", "changed", "removed", "moved"] as const
  return kinds
    .filter((kind) => counts[kind] > 0)
    .map((kind) => ({
      kind,
      text: `${plural(counts[kind], "panel")} ${kind}`,
    }))
}

export function versionStepText(
  proposal: Pick<Proposal, "latest_version" | "target_version" | "state">
): string | null {
  if (proposal.target_version === null) return null
  if (proposal.state === "merged") return `version ${proposal.target_version}`
  return `version ${proposal.latest_version} → ${proposal.target_version}`
}

export const changeWords: Record<PanelChange["change"], string> = {
  added: "Added",
  changed: "Changed",
  removed: "Removed",
  moved: "Moved",
}

function panelName(change: Pick<PanelChange, "title" | "id">): string {
  return change.title === "" ? change.id : change.title
}

export function removalText(
  change: Pick<PanelChange, "title" | "id" | "comments">,
  baseVersion: number
): string {
  const name = `the panel “${panelName(change)}”`
  const comments = change.comments ?? 0
  if (comments === 0) return `This removes ${name}.`
  return `This removes ${name} and its ${plural(comments, "comment")}. They stay in version ${baseVersion}.`
}

export type ProposalView = {
  status: string
  tone: "ok" | "warning" | "none"
  note: string | null
}

function waitingName(proposal: Pick<Proposal, "waiting_for">): string {
  const user = proposal.waiting_for?.user ?? null
  return user === null ? "an editor" : user.name
}

function waitingNote(
  proposal: Pick<Proposal, "waiting_for" | "allowed_actions">,
  dashboardTitle: string | undefined
): string {
  const user = proposal.waiting_for?.user ?? null
  const to =
    user === null
      ? "its editors and to their Inbox"
      : `${user.name}, its editor, and to their Inbox`
  if (proposal.allowed_actions.includes("merge"))
    return `The proposal went to ${to}.`
  const dashboard = dashboardTitle ?? "this dashboard"
  return `You can comment on ${dashboard} but not edit it, so the proposal went to ${to}.`
}

export function proposalView(
  proposal: Pick<
    Proposal,
    | "state"
    | "awaits"
    | "waiting_for"
    | "merged_version"
    | "closed_by"
    | "author"
    | "allowed_actions"
  >,
  viewerId: string,
  dashboardTitle?: string
): ProposalView {
  switch (proposal.state) {
    case "merged":
      return {
        status:
          proposal.merged_version === null
            ? "Applied"
            : `Applied as version ${proposal.merged_version}`,
        tone: "ok",
        note: null,
      }
    case "discarded":
      return {
        status:
          proposal.awaits === "editors" &&
          proposal.closed_by?.id === proposal.author.id
            ? "Withdrawn"
            : "Discarded",
        tone: "none",
        note: "Nothing changed on the dashboard.",
      }
    case "open":
      if (proposal.waiting_for?.kind === "editors") {
        return {
          status: waitingStatus(proposal) ?? "",
          tone: "warning",
          note:
            proposal.author.id === viewerId
              ? waitingNote(proposal, dashboardTitle)
              : null,
        }
      }
      return {
        status: "Proposal ready",
        tone: "warning",
        note: null,
      }
  }
}

export function waitingStatus(
  proposal: Pick<Proposal, "state" | "waiting_for">
): string | null {
  if (proposal.state !== "open" || proposal.waiting_for?.kind !== "editors") {
    return null
  }
  return `Waiting for ${waitingName(proposal)}`
}

export function queryCheckText(
  check: Proposal["query_check"] | undefined
): string | null {
  if (check == null || check.checked_panels === 0) return null
  return `Every new query ran once before the proposal was made: ${check.panels_with_data} of ${check.checked_panels} returned data.`
}

export function waitsForEditors(
  proposal: Pick<Proposal, "state" | "waiting_for">
): boolean {
  return proposal.state === "open" && proposal.waiting_for?.kind === "editors"
}

export function specDiffHeader(
  proposal: Pick<Proposal, "base_version" | "target_version">,
  dashboardTitle: string | undefined
): string {
  const slug = dashboardTitle === undefined ? "" : slugOf(dashboardTitle)
  const step =
    proposal.target_version === null
      ? `v${proposal.base_version}`
      : `v${proposal.base_version} → v${proposal.target_version}`
  return `ObserveSpec · ${slug === "" ? "dashboard" : slug} · ${step}`
}

export type PreviewTile = {
  id: string
  title: string
  change: PanelChange["change"] | null
  note: string | null
}

export type ProposalPreview = {
  tiles: PreviewTile[]
  unchanged: number
}

type SpecPanel = { id: string; title: string; type: string }

function specPanels(panels: unknown, into: SpecPanel[]): SpecPanel[] {
  if (!Array.isArray(panels)) return into
  const list: unknown[] = panels
  for (const panel of list) {
    if (!isRecord(panel) || typeof panel.id !== "string") continue
    into.push({
      id: panel.id,
      title: typeof panel.title === "string" ? panel.title : "",
      type: typeof panel.type === "string" ? panel.type : "",
    })
    specPanels(panel.panels, into)
  }
  return into
}

const fieldWords: Record<string, string> = {
  queries: "queries",
  gridPos: "size and place",
  transform: "transformations",
  overrides: "overrides",
  display: "display options",
  datasource: "datasource",
  description: "description",
  type: "panel type",
  thresholds: "thresholds",
  unit: "unit",
  mappings: "value mappings",
  links: "links",
}

function listWords(words: readonly string[]): string {
  if (words.length <= 1) return words.join("")
  return `${words.slice(0, -1).join(", ")} and ${words.at(-1) ?? ""}`
}

function capitalized(text: string): string {
  return text.charAt(0).toUpperCase() + text.slice(1)
}

function addedThresholds(changes: readonly GroupedChange[]): number[] | null {
  const values: number[] = []
  for (const change of changes) {
    if (!/^thresholds(\.\d+)?$/.test(change.field)) continue
    if (change.op !== "add") return null
    const added: unknown[] = Array.isArray(change.to) ? change.to : [change.to]
    for (const step of added) {
      if (!isRecord(step) || typeof step.value !== "number") return null
      values.push(step.value)
    }
  }
  return values.length === 0 ? null : values
}

function changedNote(
  fields: readonly string[],
  changes: readonly GroupedChange[]
): string | null {
  const parts: string[] = []
  const renamed = changes.find(
    (change) => change.field === "title" && typeof change.from === "string"
  )
  if (renamed !== undefined && typeof renamed.from === "string")
    parts.push(`renamed from “${renamed.from}”`)
  let rest = fields.filter((field) => field !== "title")
  if (rest.includes("thresholds")) {
    const values = addedThresholds(changes)
    if (values !== null) {
      parts.push(
        `${values.length === 1 ? "threshold" : "thresholds"} ${listWords(values.map(String))} added`
      )
      rest = rest.filter((field) => field !== "thresholds")
    }
  }
  if (rest.length > 0) {
    parts.push(
      `${listWords(rest.map((field) => fieldWords[field] ?? field))} changed`
    )
  }
  return parts.length === 0 ? null : capitalized(parts.join("; "))
}

export function proposalPreview(
  proposal: Pick<
    Proposal,
    "spec" | "panel_changes" | "diff" | "target_version"
  >,
  limit = 9
): ProposalPreview {
  const changes = new Map(
    proposal.panel_changes.map((change) => [change.id, change])
  )
  const groups = new Map(
    groupChanges(proposal.diff, {
      from: new Map(),
      to: panelTitles(proposal.spec),
    }).map((group) => [group.key, group.changes])
  )
  const panels = specPanels(proposal.spec.panels, []).filter(
    (panel) => panel.type !== "row" || changes.has(panel.id)
  )
  const removed = proposal.panel_changes.filter(
    (change) => change.change === "removed"
  )
  const changedCount =
    panels.filter((panel) => changes.has(panel.id)).length + removed.length
  let room = Math.max(0, limit - changedCount)
  let unchanged = 0
  const tiles: PreviewTile[] = []
  for (const panel of panels) {
    const change = changes.get(panel.id)
    if (change === undefined) {
      if (room === 0) {
        unchanged++
        continue
      }
      room--
    }
    tiles.push(tileOf(panel, change, groups, proposal.target_version))
  }
  for (const change of removed) {
    tiles.push(tileOf(change, change, groups, proposal.target_version))
  }
  return { tiles, unchanged }
}

function tileOf(
  panel: Pick<PanelChange, "id" | "title">,
  change: PanelChange | undefined,
  groups: ReadonlyMap<string, GroupedChange[]>,
  targetVersion: number | null
): PreviewTile {
  const title = panelName(panel)
  switch (change?.change) {
    case undefined:
      return { id: panel.id, title, change: null, note: null }
    case "changed":
      return {
        id: panel.id,
        title,
        change: "changed",
        note: changedNote(change.fields, groups.get(`panel:${panel.id}`) ?? []),
      }
    case "removed":
      return {
        id: panel.id,
        title,
        change: "removed",
        note: targetVersion === null ? null : `Not in version ${targetVersion}`,
      }
    case "added":
    case "moved":
      return { id: panel.id, title, change: change.change, note: null }
  }
}

export function applyLabel(proposal: Pick<Proposal, "target_version">): string {
  return proposal.target_version === null
    ? "Apply"
    : `Apply as version ${proposal.target_version}`
}

export type ApplyState =
  | { kind: "apply"; label: string }
  | { kind: "review" }
  | { kind: "closed"; text: string }

export function applyState(
  proposal: Pick<
    Proposal,
    | "state"
    | "merged_version"
    | "allowed_actions"
    | "target_version"
    | "mergeability"
  >
): ApplyState {
  switch (proposal.state) {
    case "merged":
      return {
        kind: "closed",
        text:
          proposal.merged_version === null
            ? "Applied"
            : `Applied as version ${proposal.merged_version}`,
      }
    case "discarded":
      return { kind: "closed", text: "Discarded" }
    case "open":
      if (!proposal.allowed_actions.includes("merge")) {
        return { kind: "closed", text: "Waiting for an Editor" }
      }
      return applyHint(proposal) === null
        ? { kind: "apply", label: applyLabel(proposal) }
        : { kind: "review" }
  }
}

export function applyHint(
  proposal: Pick<Proposal, "mergeability">
): string | null {
  switch (proposal.mergeability) {
    case "behind_conflicting":
      return "The dashboard changed since this proposal. Open the proposal to choose what to keep."
    case "blocked":
      return "The dashboard changed in a way this proposal cannot merge onto. Ask for the change again."
    default:
      return null
  }
}
