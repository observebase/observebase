import { isRenderable } from "@/panels"
import { findPanel, isDataPanel, type Dashboard, type DataPanel } from "@/spec"

export function layoutPanelOf(spec: Dashboard, id: string | undefined) {
  if (id === undefined) return undefined
  const panel = findPanel(spec, id)?.panel
  return panel === undefined || panel.type === "row" ? undefined : panel
}

export function inspectablePanelOf(
  spec: Dashboard,
  id: string | undefined
): DataPanel | undefined {
  const panel = layoutPanelOf(spec, id)
  return panel !== undefined && isDataPanel(panel) && isRenderable(panel.type)
    ? panel
    : undefined
}
