import type { components } from "@/api/schema.gen"
import { isOneOf } from "@/lib/parse"
import { validatePagingSearch, type PagingSearch } from "@/lib/paging"

export type TrashItem = components["schemas"]["TrashItem"]
export type TrashKind = TrashItem["kind"]

export const trashKinds: readonly TrashKind[] = [
  "dashboard",
  "observation",
  "rca",
]

export type TrashSearch = PagingSearch & {
  kind?: TrashKind | undefined
}

export function parseTrashSearch(search: Record<string, unknown>): TrashSearch {
  return {
    kind: isOneOf(trashKinds, search.kind) ? search.kind : undefined,
    ...validatePagingSearch(search),
  }
}

export const trashKindText: Record<TrashKind, string> = {
  dashboard: "Dashboard",
  observation: "Observation",
  rca: "RCA revision",
}

export const trashKindsText: Record<TrashKind, string> = {
  dashboard: "dashboards",
  observation: "observations",
  rca: "RCA revisions",
}

export function emptyTrashTitle(kind: TrashKind | undefined): string {
  return kind === undefined
    ? "The trash is empty."
    : `No deleted ${trashKindsText[kind]}.`
}

export function trashItemTitle(item: TrashItem): string {
  return item.kind === "rca" && item.revision !== null
    ? `${item.title}, revision ${String(item.revision)}`
    : item.title
}

export function purgeDescription(kind: TrashKind): string {
  switch (kind) {
    case "dashboard":
      return "Its versions and comments are deleted for good. Its agent runs and their cost are kept. This cannot be undone."
    case "observation":
      return "Its blocks and RCA revisions are deleted for good. Its runs and their cost are kept. This cannot be undone."
    case "rca":
      return "The revision and its frozen panels are deleted for good. This cannot be undone."
  }
}

export type RestoreTarget =
  | { kind: "dashboard"; id: string }
  | { kind: "observation"; id: string }
  | { kind: "rca"; observationId: string; revision: number }

export function restoreTarget(item: TrashItem): RestoreTarget | null {
  switch (item.kind) {
    case "dashboard":
      return { kind: "dashboard", id: item.id }
    case "observation":
      return { kind: "observation", id: item.id }
    case "rca":
      return item.observation_id === null || item.revision === null
        ? null
        : {
            kind: "rca",
            observationId: item.observation_id,
            revision: item.revision,
          }
  }
}
