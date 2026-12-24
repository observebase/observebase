import { useMemo } from "react"

import { isRangeTooLong, refreshToMs, timeOptionsFor } from "@/lib/time"
import type { Dashboard } from "@/spec"

import type { DashboardSearch } from "./search"
import { effectiveRefresh } from "./time-picker-settings"
import { useViewZone } from "./view-zone"

export type TimeRange = ReturnType<typeof useTimeRange>

export function useTimeRange(spec: Dashboard, search: DashboardSearch) {
  const { own: ownZone, view: viewZone } = useViewZone(spec.timezone, search.tz)
  const timeOptions = useMemo(
    () =>
      timeOptionsFor(
        viewZone === undefined ? spec : { ...spec, timezone: viewZone }
      ),
    [spec, viewZone]
  )
  const from = search.from ?? spec.time.from
  const to = search.to ?? spec.time.to
  const chosen = useMemo(
    () => ({
      ...(search.from === undefined ? {} : { from: search.from }),
      ...(search.to === undefined ? {} : { to: search.to }),
    }),
    [search.from, search.to]
  )
  const tooLong = useMemo(
    () => isRangeTooLong(from, to, undefined, timeOptions),
    [from, to, timeOptions]
  )
  const refreshValue = effectiveRefresh(search.refresh, spec)
  return {
    from,
    to,
    chosen,
    tooLong,
    ownZone,
    viewZone,
    timeOptions,
    refreshValue,
    refreshMs: refreshToMs(refreshValue),
    pickerShown: spec.timePicker?.hidden !== true,
  }
}
