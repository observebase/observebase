import { useEffect } from "react"

import type { Dashboard } from "@/spec"

import { layoutPanelOf } from "./panel-lookup"
import { useSelectedPanel, useSelectionStore } from "./selection-store"

export function useShownSelection(
  dashboardId: string,
  spec: Dashboard,
  pinnedVersion: number | undefined
): string | null {
  const stored = useSelectedPanel(dashboardId)
  const selection =
    stored !== null && layoutPanelOf(spec, stored) !== undefined ? stored : null
  useEffect(() => {
    useSelectionStore.getState().clear()
  }, [dashboardId, pinnedVersion])
  const selectionGone = stored !== null && selection === null
  useEffect(() => {
    if (selectionGone) useSelectionStore.getState().clear()
  }, [selectionGone])
  return selection
}
