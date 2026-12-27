import { blockTitle } from "./block-rows"
import type { BlockVersion } from "./page-history-queries"
import type { Block } from "./queries"

export type Moment = {
  key: string
  at: string
  author: BlockVersion["author"]
  suggestedBy: BlockVersion["suggested_by"]
  versions: readonly BlockVersion[]
  start: number
  end: number
}

const sameSittingMs = 5 * 60_000

function whoKey({ author, suggested_by: suggested }: BlockVersion): string {
  return [author, suggested]
    .map((each) => `${each?.kind}:${each?.id}:${each?.run_id}:${each?.origin}`)
    .join()
}

function belongsTo(moment: Moment, version: BlockVersion): boolean {
  const [newest] = moment.versions
  return (
    newest !== undefined &&
    whoKey(newest) === whoKey(version) &&
    Date.parse(moment.at) - Date.parse(version.created_at) <= sameSittingMs &&
    !moment.versions.some(({ block_id: id }) => id === version.block_id)
  )
}

export function momentsOf(versions: readonly BlockVersion[]): Moment[] {
  const moments: Moment[] = []
  versions.forEach((version, index) => {
    const open = moments.at(-1)
    if (open !== undefined && belongsTo(open, version)) {
      moments[moments.length - 1] = {
        ...open,
        versions: [...open.versions, version],
        end: index + 1,
      }
      return
    }
    moments.push({
      key: `${version.block_id}:${version.version}`,
      at: version.created_at,
      author: version.author,
      suggestedBy: version.suggested_by,
      versions: [version],
      start: index,
      end: index + 1,
    })
  })
  return moments
}

type Latest = ReadonlyMap<string, BlockVersion>

function latestFrom(versions: readonly BlockVersion[], from: number): Latest {
  const latest = new Map<string, BlockVersion>()
  for (const version of versions.slice(from)) {
    if (!latest.has(version.block_id)) latest.set(version.block_id, version)
  }
  return latest
}

function isOnPage(version: BlockVersion | undefined): version is BlockVersion {
  return version !== undefined && !version.removed && version.state === "live"
}

export function needsOlder(
  versions: readonly BlockVersion[],
  blocks: readonly Block[],
  { end }: Moment
): boolean {
  if (end === versions.length) return true
  const known = latestFrom(versions, end)
  const oldest = new Map(
    versions.map((version) => [version.block_id, version.version])
  )
  const ids = new Set([...oldest.keys(), ...blocks.map(({ id }) => id)])
  return [...ids].some((id) => !known.has(id) && oldest.get(id) !== 1)
}

function placeChanges(versions: readonly BlockVersion[]): BlockVersion[][] {
  const gone = new Map<string, boolean>()
  const saves = new Map<string, BlockVersion[]>()
  for (const version of versions.toReversed()) {
    const { block_id: id, removed, created_at: at } = version
    if (removed !== (gone.get(id) ?? true)) {
      saves.set(at, [...(saves.get(at) ?? []), version])
    }
    gone.set(id, removed)
  }
  return [...saves.values()].reverse()
}

function orderBefore(
  order: readonly string[],
  save: readonly BlockVersion[]
): string[] {
  const added = new Set(
    save.filter(({ removed }) => !removed).map(({ block_id: id }) => id)
  )
  const earlier = order.filter((id) => !added.has(id))
  const removed = save
    .filter((version) => version.removed)
    .toSorted((a, b) => a.position - b.position)
  for (const { block_id: id, position } of removed) {
    earlier.splice(position, 0, id)
  }
  return earlier
}

function besideNeighbors(
  shown: readonly string[],
  order: readonly string[]
): string[] {
  const whole = [...shown]
  order.forEach((id, index) => {
    if (whole.includes(id)) return
    const previous = order[index - 1]
    whole.splice(
      previous === undefined ? 0 : whole.indexOf(previous) + 1,
      0,
      id
    )
  })
  return whole
}

function pageOrder(
  versions: readonly BlockVersion[],
  blocks: readonly Block[],
  { at, start, end }: Moment
): string[] {
  const since = versions
    .slice(0, start)
    .filter(({ created_at: saved }) => saved !== at)
  const later = new Set(since)
  const ofMoment = new Set(versions.slice(since.length, end))
  const saves = placeChanges(versions)
  let order = blocks
    .toSorted((a, b) => a.position - b.position)
    .map(({ id }) => id)
  for (const save of saves) {
    if (save.some((version) => later.has(version))) {
      order = orderBefore(order, save)
    }
  }
  let shown = order
  for (const save of saves) {
    if (save.some((version) => ofMoment.has(version))) {
      order = orderBefore(order, save)
      shown = besideNeighbors(shown, order)
    }
  }
  return shown
}

export type BlockThen = {
  id: string
  before: BlockVersion | null
  after: BlockVersion | null
}

export function pageAt(
  versions: readonly BlockVersion[],
  blocks: readonly Block[],
  moment: Moment
): BlockThen[] {
  const before = latestFrom(versions, moment.end)
  const after = latestFrom(versions, moment.start)
  return pageOrder(versions, blocks, moment).flatMap((id) => {
    const [was, is] = [before.get(id), after.get(id)]
    const then = {
      id,
      before: isOnPage(was) ? was : null,
      after: isOnPage(is) ? is : null,
    }
    return then.before === null && then.after === null ? [] : [then]
  })
}

export function blockAsOf(
  observationId: string,
  version: BlockVersion,
  onPage: Block | undefined
): Block {
  return {
    id: version.block_id,
    observation_id: observationId,
    kind: version.kind,
    state: version.state,
    position: version.position,
    width: version.width,
    height: onPage?.height ?? null,
    version: version.version,
    body: version.body,
    snapshot_id: version.snapshot_id,
    run_id: version.run_id,
    created_by: onPage?.created_by ?? version.author,
    agent_text: version.agent_text,
    created_at: version.created_at,
    updated_at: version.created_at,
    allowed_actions: [],
  }
}

const kindNames = {
  text: "",
  panel: "the panel ",
  snapshot: "a snapshot",
  run: "a run",
} as const

function nameOf(observationId: string, version: BlockVersion): string {
  const kind = kindNames[version.kind]
  return version.kind === "snapshot" || version.kind === "run"
    ? kind
    : `${kind}${blockTitle(blockAsOf(observationId, version, undefined))}`
}

export function changeTexts(
  observationId: string,
  versions: readonly BlockVersion[],
  moment: Moment
): { version: BlockVersion; text: string }[] {
  const before = latestFrom(versions, moment.end)
  return moment.versions.map((version) => {
    const was = before.get(version.block_id)
    const name = nameOf(observationId, version)
    return { version, text: `${verbOf(version, was)} ${name}` }
  })
}

function verbOf(version: BlockVersion, was: BlockVersion | undefined): string {
  if (version.removed) {
    return version.state === "requested" ? "Discarded" : "Removed"
  }
  if (version.state === "requested") return "Suggested"
  if (was === undefined) return version.version === 1 ? "Added" : "Edited"
  if (was.removed) return "Brought back"
  return was.state === "requested" ? "Kept" : "Edited"
}
