import { useEffect, useRef } from "react"

import { pageSearch, type ListSearch } from "./list-filters"
import type { ListedDashboards } from "./use-listed-dashboards"

export function usePageFocus(
  search: ListSearch,
  { page, query, settled, clampTo }: ListedDashboards,
  onSearchChange: (next: ListSearch) => void
) {
  const regionRef = useRef<HTMLDivElement>(null)
  const retryRef = useRef<HTMLButtonElement>(null)
  const focusIntent = useRef<number | null>(null)

  const { q, made_by: madeBy, datasource, folder, kind, sort } = search
  const tags = search.tag?.join(",")
  useEffect(() => {
    focusIntent.current = null
  }, [q, madeBy, datasource, tags, folder, kind, sort])

  useEffect(() => {
    if (clampTo === null) return
    focusIntent.current = null
    onSearchChange(pageSearch(search, clampTo))
  }, [clampTo, search, onSearchChange])

  const failed = query.isError
  useEffect(() => {
    if (focusIntent.current !== page) return
    if (failed) {
      focusIntent.current = null
      retryRef.current?.focus()
    } else if (settled && clampTo === null) {
      focusIntent.current = null
      regionRef.current?.focus({ preventScroll: true })
      regionRef.current?.scrollIntoView({ block: "start" })
    }
  }, [page, failed, settled, clampTo])

  const onNavigate = (target: number) => {
    focusIntent.current = target
  }
  return { regionRef, retryRef, onNavigate }
}
