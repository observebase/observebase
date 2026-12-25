import type { components } from "@/api/schema.gen"
import { validatePagingSearch, type PagingSearch } from "@/lib/paging"

export type ServiceOwner = components["schemas"]["ServiceOwner"]

export type ServicesSearch = PagingSearch & {
  view?: "map" | undefined
  q?: string | undefined
  owner?: string | undefined
}

const maxQueryLength = 200
const ownerPattern =
  /^(user|user_group):[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$/i

export function ownerParam(owner: Pick<ServiceOwner, "kind" | "id">): string {
  return `${owner.kind}:${owner.id}`
}

export function parseServicesSearch(
  raw: Record<string, unknown>
): ServicesSearch {
  const q =
    typeof raw.q === "string" ? raw.q.trim().slice(0, maxQueryLength) : ""
  return {
    view: raw.view === "map" ? "map" : undefined,
    q: q === "" ? undefined : q,
    owner:
      typeof raw.owner === "string" && ownerPattern.test(raw.owner)
        ? raw.owner
        : undefined,
    ...validatePagingSearch(raw),
  }
}
