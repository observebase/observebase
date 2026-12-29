import { isBlankDashboard } from "./blank-dashboard"
import { DashboardGrid } from "./dashboard-grid"
import { DraftGrid } from "./draft-bar"
import { useLayoutStore } from "./edit/layout-store"
import { NoPanels } from "./no-panels"
import type { usePanelInputs } from "./use-panel-inputs"
import type { RenderPanel } from "./use-panel-renderer"
import type { ShownSpec } from "./use-shown-spec"
import type { ViewMode } from "./use-view-mode"
import { ViewedPanel } from "./viewed-panel"

type Props = {
  dashboardId: string
  shown: ShownSpec
  inputs: ReturnType<typeof usePanelInputs>
  mode: ViewMode
  mayEdit: boolean
  freshPanels: ReadonlySet<string>
  onAddPanel: (() => void) | null
  onCloseView: () => void
  renderPanel: RenderPanel
}

export function DashboardBody({
  dashboardId,
  shown: { spec, editing },
  inputs: { selections, values },
  mode: {
    shownDraft,
    viewed,
    detailsBlockedBy,
    layout,
    layoutEditable,
    selectedId,
  },
  mayEdit,
  freshPanels,
  onAddPanel,
  onCloseView,
  renderPanel,
}: Props) {
  const setLayout = useLayoutStore((state) => state.setLayout)
  if (shownDraft !== null) return <DraftGrid draft={shownDraft} />
  if (viewed) {
    return (
      <ViewedPanel
        panel={viewed}
        selections={selections}
        renderPanel={renderPanel}
        onBack={onCloseView}
      />
    )
  }
  if (isBlankDashboard(spec)) {
    return (
      <NoPanels
        mayEdit={mayEdit}
        onAddPanel={onAddPanel}
        blockedBy={detailsBlockedBy}
      />
    )
  }
  return (
    <DashboardGrid
      dashboardId={dashboardId}
      spec={spec}
      selections={selections}
      values={values}
      editable={layoutEditable}
      layout={layout}
      onLayoutChange={layout ? setLayout : undefined}
      selectedId={selectedId}
      newPanelIds={editing ? undefined : freshPanels}
      renderPanel={renderPanel}
    />
  )
}
