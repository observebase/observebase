import { findPanel, type Dashboard } from "@/spec"

import { useRowStore } from "./row-store"

export function expandRowOf(
  spec: Dashboard,
  dashboardId: string,
  panelId: string
) {
  const row = findPanel(spec, panelId)?.row
  if (row === undefined) return
  const { collapsed, toggle } = useRowStore.getState()
  const initial = row.collapsed ?? false
  if (collapsed[dashboardId]?.[row.id] ?? initial) {
    toggle(dashboardId, row.id, initial)
  }
}
