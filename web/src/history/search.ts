import { firstText } from "@/lib/search"
import { validateBack } from "@/dashboards/search"
import { validatePagingSearch, type PagingSearch } from "@/lib/paging"

export type HistorySearch = PagingSearch & {
  from?: number | undefined
  to?: number | undefined
  back?: string | undefined
}

export function versionChangesSearch(version: number): {
  from?: number
  to: number
} {
  return version > 1 ? { from: version - 1, to: version } : { to: version }
}

const versionNumber = /^(0|[1-9][0-9]{0,8})$/

function versionParam(value: unknown): number | undefined {
  const text = firstText(value)
  return text !== undefined && versionNumber.test(text)
    ? Number(text)
    : undefined
}

export function validateHistorySearch(
  raw: Record<string, unknown>
): HistorySearch {
  return {
    from: versionParam(raw.from),
    to: versionParam(raw.to),
    back: validateBack(raw.back),
    ...validatePagingSearch(raw),
  }
}
