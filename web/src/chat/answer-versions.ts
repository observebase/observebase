import type { components } from "@/api/schema.gen"

type RunVersion = components["schemas"]["RunVersion"]

export type VersionPick = { runId: string; newestId: string }

export function versionIds(
  versions: readonly RunVersion[] | undefined
): string[] {
  return (versions ?? []).map((version) => version.id)
}

export function shownVersionId(
  newestId: string,
  pick: VersionPick | null
): string {
  return pick !== null && pick.newestId === newestId ? pick.runId : newestId
}

export function versionPosition(
  ids: readonly string[],
  shownId: string
): number | null {
  const index = ids.indexOf(shownId)
  return index < 0 ? null : index + 1
}

export function positionText(position: number, total: number): string {
  return `${position} of ${total}`
}

export function neighborVersionId(
  ids: readonly string[],
  shownId: string,
  step: -1 | 1
): string | null {
  const index = ids.indexOf(shownId)
  if (index < 0) return null
  return ids[index + step] ?? null
}
