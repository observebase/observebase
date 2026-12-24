import { useCallback } from "react"
import { useQuery, useQueryClient } from "@tanstack/react-query"

import { asDashboardSpec, latestDashboardQuery } from "@/dashboards/queries"
import { allPanels, panelTitle } from "@/spec"

type PanelRef = { id: string; title: string }

export const noPanelValue = "*"

export function panelItems(
  noPanelLabel: string,
  panels: readonly { id: string; title: string }[]
): { value: string; label: string }[] {
  return [
    { value: noPanelValue, label: noPanelLabel },
    ...panels.map((panel) => ({
      value: panel.id,
      label: panel.title === "" ? "Untitled panel" : panel.title,
    })),
  ]
}

export function useLatestPanelRefs(
  dashboardId: string
): PanelRef[] | undefined {
  const queryClient = useQueryClient()
  const select = useCallback(
    (envelope: { version: { spec: unknown } }): PanelRef[] =>
      allPanels(asDashboardSpec(envelope.version.spec)).map(({ panel }) => ({
        id: panel.id,
        title: panelTitle(panel),
      })),
    []
  )
  return useQuery({
    ...latestDashboardQuery(queryClient, dashboardId),
    staleTime: Infinity,
    select,
  }).data
}
