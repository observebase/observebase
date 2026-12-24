import {
  searchPageSize,
  validPage,
  validPageSize,
  type SearchPageSize,
} from "@/lib/paging"

export type DatasourcesSearch = {
  page?: number | undefined
  page_size?: SearchPageSize | undefined
}

export function parseDatasourcesSearch(
  search: Record<string, unknown>
): DatasourcesSearch {
  const page = validPage(search.page)
  return {
    page: page !== undefined && page > 1 ? page : undefined,
    page_size: searchPageSize(validPageSize(search.page_size)),
  }
}
