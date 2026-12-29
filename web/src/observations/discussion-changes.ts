import type { DiscussionChange } from "@/discussion/discussion-model"
import type { ActivityEvent } from "@/live/activity-match"
import { isDataPanel } from "@/spec"

import { blockTitle } from "./block-rows"
import {
  datasourceUidOf,
  panelBlockBody,
  snapshotIdOf,
} from "./blocks/block-data"
import type { Block, Observation } from "./queries"

type ChangeContext = {
  folderTitle: string
  folderTitles?: ReadonlyMap<string, string>
  datasources: readonly { uid: string; name: string }[]
  events: readonly ActivityEvent[]
  snapshotTitles?: ReadonlyMap<string, string>
}

export const changeEventTypes = [
  "observation.created",
  "observation.updated",
  "observation.moved",
  "observation.resolved",
  "observation.reopened",
  "observation.published",
  "observation.rca_withdrawn",
  "observation.block_added",
  "observation.block_updated",
  "observation.block_removed",
  "observation.version_restored",
] as const

export function blockSubject(
  block: Block,
  snapshotTitles?: ReadonlyMap<string, string>
): string {
  const title = blockTitle(block)
  if (block.kind === "panel" && title !== "Panel") return `Panel: ${title}`
  if (block.kind === "snapshot") {
    const frozen = snapshotTitles?.get(snapshotIdOf(block) ?? "")
    if (frozen !== undefined) return `Snapshot: ${frozen}`
  }
  return title
}

function panelLine(
  block: Block,
  datasources: ChangeContext["datasources"]
): string | null {
  if (block.kind !== "panel") return null
  const body = panelBlockBody(block)
  if (body === null) return null
  const range =
    body.from !== undefined && body.to !== undefined ? "pinned" : "live"
  const uid = isDataPanel(body.panel) ? datasourceUidOf(body.panel) : undefined
  if (uid === undefined) return range
  const name = datasources.find((entry) => entry.uid === uid)?.name ?? uid
  return `${name}, ${range}`
}

function eventTitle(event: ActivityEvent): string | null {
  const { title } = event.data
  return typeof title === "string" ? title : null
}

function eventFromTitle(event: ActivityEvent): string | null {
  const { from_title } = event.data
  return typeof from_title === "string" ? from_title : null
}

function originalTitle(
  observation: Observation,
  events: readonly ActivityEvent[]
): string {
  const ordered = events.toSorted((a, b) => a.seq - b.seq)
  const created = ordered.find((event) => event.type === "observation.created")
  const first = created === undefined ? null : eventTitle(created)
  if (first !== null) return first
  for (const event of ordered) {
    const from = eventFromTitle(event)
    if (from !== null) return from
  }
  return observation.title
}

function startedFolder(
  observation: Observation,
  events: readonly ActivityEvent[],
  folderTitle: string,
  folderTitles: ReadonlyMap<string, string> | undefined
): string | null {
  const firstMove = events
    .toSorted((a, b) => a.seq - b.seq)
    .find((event) => event.type === "observation.moved")
  const { from_folder_id } = firstMove?.data ?? {}
  if (
    typeof from_folder_id !== "string" ||
    from_folder_id === observation.folder_id
  ) {
    return folderTitle
  }
  return folderTitles?.get(from_folder_id) ?? null
}

function startedDetail(title: string, folder: string | null) {
  return folder === null ? title : `${title} · In ${folder}`
}

function eventRevision(event: ActivityEvent): string {
  const { revision } = event.data
  return typeof revision === "number" ? ` revision ${revision}` : ""
}

function eventBlockId(event: ActivityEvent): string | null {
  const { block_id } = event.data
  return typeof block_id === "string" ? block_id : null
}

const plainVerbs: Record<string, (event: ActivityEvent) => string> = {
  "observation.moved": () => "moved this observation to another folder",
  "observation.resolved": () => "resolved this observation",
  "observation.reopened": () => "reopened this observation",
  "observation.published": (event) =>
    `published${eventRevision(event) || " a revision"} as an RCA`,
  "observation.rca_withdrawn": (event) =>
    `withdrew${eventRevision(event) || " a revision"} of the RCA`,
}

const kindWords: Record<string, string> = {
  panel: "a panel block",
  text: "a text block",
  snapshot: "a snapshot block",
  run: "a run block",
}

function goneBlock(
  event: ActivityEvent,
  verb: string
): { verb: string; detail: string | null } {
  const { block_kind, block_title } = event.data
  const kind =
    typeof block_kind === "string" ? kindWords[block_kind] : undefined
  return {
    verb: kind === undefined ? verb : verb.replace("a block", kind),
    detail:
      typeof block_title === "string" && block_title !== ""
        ? block_title
        : null,
  }
}

function blockVerb(event: ActivityEvent): string | null {
  switch (event.type) {
    case "observation.block_added":
      return event.data.state === "requested"
        ? "suggested a block"
        : "added a block"
    case "observation.block_updated":
      return "changed a block"
    case "observation.block_removed":
      return "removed a block"
    case "observation.version_restored":
      return eventBlockId(event) === null
        ? null
        : "restored an earlier version of a block"
    default:
      return null
  }
}

function eventChanges(
  events: readonly ActivityEvent[],
  blocks: readonly Block[],
  snapshotTitles?: ReadonlyMap<string, string>
): DiscussionChange[] {
  const changes: DiscussionChange[] = []
  const blocksById = new Map(blocks.map((block) => [block.id, block]))
  let title: string | null = null
  for (const event of events.toSorted((a, b) => a.seq - b.seq)) {
    const base = {
      key: `event:${event.seq}`,
      at: event.created_at,
      actor: event.actor,
      subject: null,
      detail: null,
    }
    const plain = plainVerbs[event.type]
    if (plain !== undefined) {
      changes.push({ ...base, verb: plain(event) })
      continue
    }
    const verb = blockVerb(event)
    if (verb !== null) {
      const editsPage = event.data.state !== "requested"
      const blockId = eventBlockId(event)
      const block = blockId === null ? undefined : blocksById.get(blockId)
      if (block === undefined) {
        changes.push({ ...base, ...goneBlock(event, verb), editsPage })
      } else if (event.type !== "observation.block_added") {
        changes.push({
          ...base,
          verb,
          editsPage,
          subject: { id: block.id, title: blockSubject(block, snapshotTitles) },
        })
      }
      continue
    }
    if (event.type === "observation.version_restored") {
      changes.push({
        ...base,
        verb: "restored an earlier version of this observation",
        editsPage: true,
      })
      continue
    }
    const next = eventTitle(event)
    const from = eventFromTitle(event)
    if (
      event.type === "observation.updated" &&
      next !== null &&
      from !== null &&
      next !== from
    ) {
      changes.push({
        ...base,
        verb: `renamed this observation from ${from} to ${next}`,
      })
    } else if (
      event.type === "observation.updated" &&
      next !== null &&
      title !== null &&
      next !== title
    ) {
      changes.push({ ...base, verb: `renamed this observation to ${next}` })
    }
    if (next !== null) title = next
  }
  return changes
}

export function observationChanges(
  observation: Observation,
  {
    folderTitle,
    folderTitles,
    datasources,
    events,
    snapshotTitles,
  }: ChangeContext
): DiscussionChange[] {
  const started: DiscussionChange = {
    key: "started",
    at: observation.created_at,
    actor: observation.created_by,
    verb: "started this observation",
    subject: null,
    detail: startedDetail(
      originalTitle(observation, events),
      startedFolder(observation, events, folderTitle, folderTitles)
    ),
  }
  const added = (observation.blocks ?? []).map((block): DiscussionChange => ({
    key: block.id,
    at: block.created_at,
    actor: block.created_by,
    verb: block.state === "requested" ? "suggested a block" : "added a block",
    subject: { id: block.id, title: blockSubject(block, snapshotTitles) },
    detail: panelLine(block, datasources),
    editsPage: block.state !== "requested",
  }))
  return [
    started,
    ...added,
    ...eventChanges(events, observation.blocks ?? [], snapshotTitles),
  ]
}
