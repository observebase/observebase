import {
  searchPageSize,
  validPage,
  validPageSize,
  type SearchPageSize,
} from "@/lib/paging"

export type ManageSearch = { from?: string }

export type ManageListSearch = ManageSearch & {
  page?: number | undefined
  page_size?: SearchPageSize | undefined
}

export function manageSearch(search: Record<string, unknown>): ManageSearch {
  return typeof search.from === "string" && search.from !== ""
    ? { from: search.from }
    : {}
}

export function manageListSearch(
  search: Record<string, unknown>
): ManageListSearch {
  const page = validPage(search.page)
  return {
    ...manageSearch(search),
    page: page !== undefined && page > 1 ? page : undefined,
    page_size: searchPageSize(validPageSize(search.page_size)),
  }
}
