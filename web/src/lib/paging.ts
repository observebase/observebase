import type { components } from "@/api/schema.gen"

export type PageMeta = components["schemas"]["PageMeta"]

export type PageItem = number | "start-ellipsis" | "end-ellipsis"

export const noCursor: string | undefined = undefined

export function pageItems(page: number, pageCount: number): PageItem[] {
  if (pageCount <= 7) {
    return Array.from({ length: pageCount }, (_, i) => i + 1)
  }
  if (page <= 4) return [1, 2, 3, 4, 5, "end-ellipsis", pageCount]
  if (page >= pageCount - 3) {
    return [
      1,
      "start-ellipsis",
      pageCount - 4,
      pageCount - 3,
      pageCount - 2,
      pageCount - 1,
      pageCount,
    ]
  }
  return [
    1,
    "start-ellipsis",
    page - 1,
    page,
    page + 1,
    "end-ellipsis",
    pageCount,
  ]
}

export const pageSizes = [50, 100, 250] as const
export type PageSize = (typeof pageSizes)[number]
export const defaultPageSize: PageSize = 50

export type SearchPageSize = Exclude<PageSize, 50>

export type PagingSearch = {
  page?: number | undefined
  page_size?: SearchPageSize | undefined
}

export function searchPageSize(
  size: PageSize | undefined
): SearchPageSize | undefined {
  return size === 50 ? undefined : size
}

const maxPage = 100_000
const maxPageOffset = 100_000

export function lastOffsetPage(pageSize: number): number {
  return Math.floor(maxPageOffset / pageSize) + 1
}

export function validatePagingSearch(
  raw: Record<string, unknown>
): PagingSearch {
  const page = validPage(raw.page)
  return {
    page: page !== undefined && page > 1 ? page : undefined,
    page_size: searchPageSize(validPageSize(raw.page_size)),
  }
}

export function pagingOf(search: PagingSearch): {
  page: number
  pageSize: PageSize
} {
  return {
    page: search.page ?? 1,
    pageSize: search.page_size ?? defaultPageSize,
  }
}

export function pageOffset(page: number, pageSize: number): number {
  return (page - 1) * pageSize
}

export function pagingSearch(page: number, pageSize: PageSize): PagingSearch {
  return {
    page: page === 1 ? undefined : page,
    page_size: searchPageSize(pageSize),
  }
}

export type PageState = {
  page: number
  pageSize: PageSize
  rows: number
  total?: number | undefined
  totalRelation: "eq" | "gte" | "unknown"
  hasNext: boolean
  hasPrev: boolean
  byOffset: boolean
  window?: number | undefined
  next?: string | undefined
  prev?: string | undefined
}

function integerOf(value: unknown): number | undefined {
  const item: unknown = Array.isArray(value) ? value[0] : value
  if (typeof item === "number") {
    return Number.isInteger(item) ? item : undefined
  }
  return typeof item === "string" && /^\d+$/.test(item)
    ? Number(item)
    : undefined
}

export function validPageSize(value: unknown): PageSize | undefined {
  const size = integerOf(value)
  return pageSizes.find((candidate) => candidate === size)
}

export function validPage(value: unknown): number | undefined {
  const page = integerOf(value)
  return page !== undefined && page >= 1 && page <= maxPage ? page : undefined
}

export function pagesByOffset(type: string): boolean {
  return (
    type === "clickhouse" ||
    type === "jaeger" ||
    type === "elasticsearch" ||
    type === "opensearch"
  )
}

const searchResultWindow = 10_000

export function lastReachablePage(type: string, pageSize: number): number {
  return type === "elasticsearch" || type === "opensearch"
    ? Math.max(1, Math.floor(searchResultWindow / pageSize))
    : Number.POSITIVE_INFINITY
}

export function pageStateOf(
  meta: PageMeta | undefined,
  rows: number,
  byOffset: boolean,
  fallback: { page: number; pageSize: PageSize; truncated?: boolean }
): PageState {
  if (meta === undefined) {
    return {
      page: fallback.page,
      pageSize: fallback.pageSize,
      rows,
      totalRelation: "unknown",
      hasNext: fallback.truncated === true,
      hasPrev: fallback.page > 1,
      byOffset,
    }
  }
  return {
    page: meta.page,
    pageSize: validPageSize(meta.page_size) ?? fallback.pageSize,
    rows,
    total: meta.total_relation === "unknown" ? undefined : meta.total,
    totalRelation: meta.total_relation,
    hasNext: meta.has_next,
    hasPrev: meta.has_prev,
    byOffset,
    window: meta.window,
    next: meta.next,
    prev: meta.prev,
  }
}

export function offsetPageState(page: {
  page: number
  pageSize: PageSize
  total: number
}): PageState {
  const before = (page.page - 1) * page.pageSize
  return {
    page: page.page,
    pageSize: page.pageSize,
    rows: Math.max(0, Math.min(page.pageSize, page.total - before)),
    total: page.total,
    totalRelation: "eq",
    hasNext: page.page * page.pageSize < page.total,
    hasPrev: page.page > 1,
    byOffset: true,
  }
}

export function pageCountOf(state: PageState): number | null {
  if (!state.byOffset || state.total === undefined) return null
  const reachable = Math.min(state.total, state.window ?? state.total)
  return Math.max(1, Math.ceil(reachable / state.pageSize))
}

export function numberedPages(state: PageState): PageItem[] {
  const count = pageCountOf(state)
  if (!state.byOffset) return []
  return count === null ? [state.page] : pageItems(state.page, count)
}

export function windowNote(state: PageState, storeName: string): string | null {
  const count = pageCountOf(state)
  if (
    count === null ||
    state.window === undefined ||
    state.total === undefined ||
    state.total <= state.window
  ) {
    return null
  }
  return `Pages stop at ${count.toLocaleString("en")}, the first ${state.window.toLocaleString("en")} documents ${storeName} will page through. Narrow the time range to reach older ones.`
}

function pageSpan(state: PageState): string {
  const first = (state.page - 1) * state.pageSize + 1
  const last = first + state.rows - 1
  return first === last
    ? first.toLocaleString("en")
    : `${first.toLocaleString("en")}-${last.toLocaleString("en")}`
}

export function spanText(state: PageState, noun: string): string {
  if (state.rows === 0) return `No ${noun}`
  return `${noun.charAt(0).toUpperCase()}${noun.slice(1)} ${pageSpan(state)}`
}

export function totalText(state: PageState, noun: string): string {
  if (state.total === undefined) {
    const seen = (state.page - 1) * state.pageSize + state.rows
    const counted = `${seen.toLocaleString("en")} ${countedNoun(seen, noun)}`
    return state.hasNext ? `More than ${counted}` : counted
  }
  const counted = `${state.total.toLocaleString("en")} ${countedNoun(state.total, noun)}`
  if (state.totalRelation === "gte") return `At least ${counted}`
  if (state.totalRelation === "unknown") return `About ${counted}`
  return counted
}

function singularOf(noun: string): string {
  if (/(ch|sh|ss|x)es$/.test(noun)) return noun.slice(0, -2)
  if (noun.endsWith("ies")) return `${noun.slice(0, -3)}y`
  return noun.endsWith("s") ? noun.slice(0, -1) : noun
}

function countedNoun(count: number, noun: string): string {
  return count === 1 ? singularOf(noun) : noun
}

export function rangeText(
  state: PageState,
  plural: string,
  qualifier = " in range"
): string {
  if (state.rows === 0) return `No ${plural}${qualifier}`
  const span = pageSpan(state)
  if (state.total === undefined) {
    return `${span} ${countedNoun(state.rows, plural)}${qualifier}`
  }
  const of =
    state.totalRelation === "gte"
      ? "of at least"
      : state.totalRelation === "unknown"
        ? "of about"
        : "of"
  return `${span} ${of} ${state.total.toLocaleString("en")} ${countedNoun(state.total, plural)}${qualifier}`
}
