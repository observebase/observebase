import { useMemo } from "react"

import type { Dashboard } from "@/spec"

import { mixesDatasources } from "./panel-datasources"
import type { VariableSource } from "./panel-source"
import type { DashboardSearch } from "./search"
import { useBlockedPanels } from "./use-blocked-panels"
import { useTimeRange } from "./use-time-range"
import { useVariables } from "./use-variables"

export function usePanelInputs(
  dashboardId: string,
  version: number,
  spec: Dashboard,
  search: DashboardSearch
) {
  const range = useTimeRange(spec, search)
  const variables = useMemo(() => spec.variables ?? [], [spec])
  const source = useMemo<VariableSource>(
    () => ({ kind: "version", dashboardId, version }),
    [dashboardId, version]
  )
  const { states, selections, values, ready, blocking, select } = useVariables({
    source,
    variables,
    from: search.from,
    to: search.to,
    timezone: range.viewZone,
    urlVars: search.vars,
  })
  const mixedDatasources = useMemo(
    () => mixesDatasources(spec, selections),
    [spec, selections]
  )
  const { blockedBy, onRetryBlocked } = useBlockedPanels(blocking)
  return {
    range,
    source,
    variables,
    states,
    selections,
    values,
    ready,
    select,
    mixedDatasources,
    blockedBy,
    onRetryBlocked,
  }
}
