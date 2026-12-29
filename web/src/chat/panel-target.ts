import { useEffect } from "react"
import { useQuery, useQueryClient } from "@tanstack/react-query"

import type { SpotTarget } from "@/conversation/send-plan"
import type { Thing } from "@/conversation/tokens"
import { asDashboardSpec, latestDashboardQuery } from "@/dashboards/queries"
import { allPanels, isRowPanel, panelTitle } from "@/spec"
import type { TextFieldRef } from "@/message-field/text-field"

import type { ContextChip } from "./context-chips"

export type ChatPanel = { id: string; title: string; onRemove: () => void }

export function panelChips(panel: ChatPanel | null): ContextChip[] {
  if (panel === null) return []
  return [
    {
      id: "panel",
      label: panel.title === "" ? "Untitled panel" : panel.title,
      onRemove: panel.onRemove,
      covers: { kind: "panel", id: panel.id },
    },
  ]
}

function panelThings(envelope: { version: { spec: unknown } }): Thing[] {
  return allPanels(asDashboardSpec(envelope.version.spec))
    .filter(({ panel }) => !isRowPanel(panel))
    .map(({ panel }) => ({
      kind: "panel",
      id: panel.id,
      name: panelTitle(panel),
      detail: "Panel",
    }))
}

const noThings: readonly Thing[] = []

export function usePanelThings(dashboardId: string | null): readonly Thing[] {
  const queryClient = useQueryClient()
  return (
    useQuery({
      ...latestDashboardQuery(queryClient, dashboardId ?? ""),
      enabled: dashboardId !== null,
      staleTime: Infinity,
      select: panelThings,
    }).data ?? noThings
  )
}

export function panelTarget(panel: ChatPanel | null): SpotTarget | undefined {
  return panel === null ? undefined : { panelId: panel.id }
}

export type AskedRun = { id: string; title: string; onRemove: () => void }

export function runChips(run: AskedRun | null): ContextChip[] {
  if (run === null) return []
  return [
    {
      id: "run",
      label: run.title,
      onRemove: run.onRemove,
      ref: { kind: "run", id: run.id },
    },
  ]
}

export function useFocusOnPanel(
  panel: Pick<ChatPanel, "id"> | null,
  field: TextFieldRef
) {
  const panelId = panel?.id
  useEffect(() => {
    if (panelId !== undefined) field.current?.focus()
  }, [panelId, field])
}
