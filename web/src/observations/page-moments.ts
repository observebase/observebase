import { blockTitle } from "./block-rows"
import type { BlockVersion } from "./page-history-queries"
import type { Block } from "./queries"

export type Moment = {
  key: string
  at: string
  author: BlockVersion["author"]
  suggestedBy: BlockVersion["author"] | null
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
      suggestedBy: version.suggested_by ?? null,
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
  const known = latestFrom(versions, end)
  const oldest = new Map(
    versions.map((version) => [version.block_id, version.version])
  )
  const ids = new Set([...oldest.keys(), ...blocks.map(({ id }) => id)])
  return [...ids].some((id) => !known.has(id) && oldest.get(id) !== 1)
}

function pageOrder(
  versions: readonly BlockVersion[],
  blocks: readonly Block[]
): string[] {
  const order = blocks
    .toSorted((a, b) => a.position - b.position)
    .map(({ id }) => id)
  const gone = [...latestFrom(versions, 0).values()]
    .filter(({ block_id: id }) => !order.includes(id))
    .toSorted(
      (a, b) =>
        Date.parse(b.created_at) - Date.parse(a.created_at) ||
        a.position - b.position
    )
  for (const { block_id: id, position } of gone) order.splice(position, 0, id)
  return order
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
  return pageOrder(versions, blocks).flatMap((id) => {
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
