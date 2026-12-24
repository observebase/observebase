import { useCallback, useEffect, useState } from "react"
import { createStore } from "zustand"

import { useActivityStacked } from "@/activity/activity-store"
import {
  inspectPaneId,
  wantsWideInspect,
  type InspectTarget,
} from "@/inspect/inspect-pane"
import type { Dashboard } from "@/spec"

import { inspectablePanelOf } from "./panel-lookup"
import { expandRowOf } from "./rows/expand-row"
import { scrollPaneIntoView, scrollPanelIntoView } from "./scroll-into-view"
import { useSetDashboardSearch } from "./search"

export function useInspectedPanel(
  dashboardId: string,
  spec: Dashboard,
  inspect: string | undefined
) {
  const setSearch = useSetDashboardSearch()
  const panel = inspectablePanelOf(spec, inspect)
  const panelId = panel?.id
  const wide = panel !== undefined && wantsWideInspect(panel)
  const stacked = useActivityStacked(wide)
  const [targets] = useState(() =>
    createStore<InspectTarget | null>(() => null)
  )
  const publishTarget = useCallback(
    (target: InspectTarget | null) => targets.setState(target, true),
    [targets]
  )
  useEffect(() => {
    if (panelId === undefined) return
    expandRowOf(spec, dashboardId, panelId)
    if (stacked) {
      scrollPaneIntoView(inspectPaneId)
      return
    }
    requestAnimationFrame(() => scrollPanelIntoView(panelId))
  }, [panelId, stacked, spec, dashboardId])
  const close = useCallback(
    () =>
      setSearch((state) => ({
        ...state,
        inspect: undefined,
        inspectTab: undefined,
      })),
    [setSearch]
  )
  return { panel, wide, stacked, targets, publishTarget, close }
}
