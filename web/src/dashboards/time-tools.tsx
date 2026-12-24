import type { ComponentProps } from "react"

import type { Dashboard } from "@/spec"

import type { Tool } from "./dashboard-top-row"
import { RefreshControl } from "./refresh-picker"
import { pickerQuickRanges, pickerRefreshOptions } from "./time-picker-settings"
import { TimeRangePicker } from "./time-range-picker"
import type { TimeRange } from "./use-time-range"

export function timeTools({
  dashboardId,
  spec,
  version,
  range,
  defaultRange,
}: {
  dashboardId: string
  spec: Dashboard
  version: number
  range: TimeRange
  defaultRange: ComponentProps<typeof TimeRangePicker>["defaultRange"]
}): Tool[] {
  const refresh: Tool = {
    key: "refresh",
    row: (
      <RefreshControl
        dashboardId={dashboardId}
        version={version}
        auto={
          range.pickerShown
            ? { value: range.refreshValue, choices: pickerRefreshOptions(spec) }
            : null
        }
      />
    ),
  }
  if (!range.pickerShown) return [refresh]
  return [
    {
      key: "time",
      row: (
        <TimeRangePicker
          dashboardId={dashboardId}
          from={range.from}
          to={range.to}
          quickRanges={pickerQuickRanges(spec)}
          zone={{
            value: range.viewZone ?? "browser",
            dashboardZone: range.ownZone,
          }}
          defaultRange={defaultRange}
        />
      ),
    },
    refresh,
  ]
}
