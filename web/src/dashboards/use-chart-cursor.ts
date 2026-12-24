import { useCallback, useLayoutEffect, useState } from "react"
import { toast } from "sonner"

import { createSharedCursor, type CursorSync } from "@/panels/shared-cursor"
import type { Dashboard } from "@/spec"

import {
  cursorOverride,
  cursorSyncLabel,
  nextCursorSync,
  savedCursorSync,
  useCursorSyncShortcut,
} from "./cursor-sync"
import { useSetDashboardSearch, type DashboardSearch } from "./search"

export function useChartCursor(spec: Dashboard, search: DashboardSearch) {
  const setSearch = useSetDashboardSearch()
  const [cursor] = useState(createSharedCursor)
  const savedCursor = savedCursorSync(spec)
  const cursorSync = search.cursor ?? savedCursor
  useLayoutEffect(() => cursor.setMode(cursorSync), [cursor, cursorSync])
  const chooseCursorSync = useCallback(
    (next: CursorSync) =>
      setSearch(
        (state) => ({ ...state, cursor: cursorOverride(next, savedCursor) }),
        { replace: true }
      ),
    [setSearch, savedCursor]
  )
  useCursorSyncShortcut(() => {
    const next = nextCursorSync(cursorSync)
    chooseCursorSync(next)
    toast(`Chart hover: ${cursorSyncLabel(next)}`)
  })
  return { cursor, cursorSync, chooseCursorSync }
}
