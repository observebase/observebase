import {
  isRowPanel,
  type Dashboard,
  type LayoutPanel,
  type Panel,
} from "@/spec"

function editPanel(
  spec: Dashboard,
  panelId: string,
  edit: (panel: LayoutPanel) => LayoutPanel[]
): Dashboard {
  const edited = (panel: LayoutPanel) =>
    panel.id === panelId ? edit(panel) : [panel]
  return {
    ...spec,
    panels: spec.panels.flatMap((panel): Panel[] => {
      if (!isRowPanel(panel)) return edited(panel)
      return panel.panels === undefined
        ? [panel]
        : [{ ...panel, panels: panel.panels.flatMap(edited) }]
    }),
  }
}

export function withResponsive(
  spec: Dashboard,
  panelId: string,
  responsive: boolean
): Dashboard {
  return editPanel(spec, panelId, (panel) => {
    const next = { ...panel }
    if (responsive) delete next.responsive
    else next.responsive = false
    return [next]
  })
}

export function withoutPanel(spec: Dashboard, panelId: string): Dashboard {
  return editPanel(spec, panelId, () => [])
}
