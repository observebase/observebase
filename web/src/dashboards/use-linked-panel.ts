import { useCallback, useEffect, useState } from "react"

import type { Dashboard } from "@/spec"

import { expandRowOf } from "./rows/expand-row"
import type { DashboardSearch } from "./search"

export function useLinkedPanel(
  dashboardId: string,
  spec: Dashboard,
  search: DashboardSearch
) {
  const [linkedPanel, setLinkedPanel] = useState(search.panel)
  const [focuses] = useState(search.edit === undefined)
  useEffect(() => {
    if (linkedPanel !== undefined) expandRowOf(spec, dashboardId, linkedPanel)
  }, [linkedPanel, spec, dashboardId])
  const clearLinkedPanel = useCallback(() => setLinkedPanel(undefined), [])
  return {
    panelToFocus: focuses ? linkedPanel : undefined,
    clearLinkedPanel,
  }
}
