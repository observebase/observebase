import { shift, zoomOut } from "@/lib/time-shift"
import { useDashboardShortcuts } from "@/shortcuts/use-dashboard-shortcuts"

import { useSetDashboardSearch } from "./search"
import type { TimeRange } from "./use-time-range"

export function useTimeShortcuts({
  from,
  to,
  timeOptions,
  pickerShown,
}: TimeRange) {
  const setSearch = useSetDashboardSearch()
  const moveRange =
    (move: (now: number) => { from: string; to: string } | null) => () => {
      const next = move(Date.now())
      if (next) setSearch((state) => ({ ...state, ...next }))
    }
  useDashboardShortcuts(
    pickerShown
      ? {
          zoomOut: moveRange((now) => zoomOut(from, to, now, timeOptions)),
          shiftBack: moveRange((now) => shift(from, to, now, -1, timeOptions)),
          shiftForward: moveRange((now) =>
            shift(from, to, now, 1, timeOptions)
          ),
        }
      : {}
  )
}
