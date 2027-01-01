import { validatePagingSearch, type PagingSearch } from "@/lib/paging"

export type ActionRequestsSearch = PagingSearch & { state?: "all" | undefined }

export function parseActionRequestsSearch(
  search: Record<string, unknown>
): ActionRequestsSearch {
  return {
    state: search.state === "all" ? "all" : undefined,
    ...validatePagingSearch(search),
  }
}
