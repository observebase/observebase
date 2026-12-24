import { isOneOf } from "@/lib/parse"
import { validatePagingSearch, type PagingSearch } from "@/lib/paging"

export const chatVisibilities = ["private", "shared"] as const
export const chatAbouts = ["home", "dashboard", "observation"] as const

export type ChatVisibility = (typeof chatVisibilities)[number]
export type ChatAbout = (typeof chatAbouts)[number]

export type ChatsSearch = PagingSearch & {
  q?: string | undefined
  dashboard?: string | undefined
  visibility?: ChatVisibility | undefined
  about?: ChatAbout | undefined
  scope?: "all" | undefined
  state?: "archived" | undefined
}

const maxQueryLength = 200
const uuidPattern =
  /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i

export function parseChatsSearch(search: Record<string, unknown>): ChatsSearch {
  const q = typeof search.q === "string" ? search.q.trim() : ""
  const dashboard =
    typeof search.dashboard === "string" && uuidPattern.test(search.dashboard)
      ? search.dashboard
      : undefined
  return {
    q: q.length > 0 && q.length <= maxQueryLength ? q : undefined,
    dashboard,
    visibility: isOneOf(chatVisibilities, search.visibility)
      ? search.visibility
      : undefined,
    about:
      dashboard === undefined && isOneOf(chatAbouts, search.about)
        ? search.about
        : undefined,
    scope: search.scope === "all" ? "all" : undefined,
    state: search.state === "archived" ? "archived" : undefined,
    ...validatePagingSearch(search),
  }
}
