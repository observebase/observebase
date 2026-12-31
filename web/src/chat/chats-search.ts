import { validatePagingSearch, type PagingSearch } from "@/lib/paging"

export type ChatsSearch = PagingSearch & {
  q?: string | undefined
  scope?: "all" | undefined
  state?: "archived" | undefined
}

const maxQueryLength = 200

export function parseChatsSearch(search: Record<string, unknown>): ChatsSearch {
  const q = typeof search.q === "string" ? search.q.trim() : ""
  return {
    q: q.length > 0 && q.length <= maxQueryLength ? q : undefined,
    scope: search.scope === "all" ? "all" : undefined,
    state: search.state === "archived" ? "archived" : undefined,
    ...validatePagingSearch(search),
  }
}
