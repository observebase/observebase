import type { DashboardDraft } from "@/observebase/draft"

import { useCanvasTool } from "./canvas-tools"
import { detailsBlockReason } from "./edit/details"
import { layoutPanelOf } from "./panel-lookup"
import { contentChange, type DashboardAccess } from "./permissions"
import type { DashboardSearch } from "./search"
import { useDock } from "./use-dock"
import { useDraftView } from "./use-draft-view"
import { useInspectedPanel } from "./use-inspected-panel"
import type { ShownSpec } from "./use-shown-spec"
import { useShownSelection } from "./use-shown-selection"
import { useOpenLayoutSession } from "./use-shown-version"

type Args = {
  dashboardId: string
  search: DashboardSearch
  shown: ShownSpec
  access: DashboardAccess
  draft: DashboardDraft | null
  gridEditable: boolean
}

function useShownDraft(
  draft: DashboardDraft | null,
  search: DashboardSearch,
  { spec, editing }: ShownSpec
) {
  const kiosk = search.kiosk === true
  const [draftView, setDraftView] = useDraftView(draft)
  const shownDraft =
    draftView === "unsaved" && !editing && !kiosk ? draft : null
  return {
    kiosk,
    draftView,
    setDraftView,
    shownDraft,
    viewed:
      shownDraft === null ? layoutPanelOf(spec, search.viewPanel) : undefined,
  }
}

function editsPanel({ edit, panel }: DashboardSearch): boolean {
  return edit !== undefined && panel !== undefined
}

function arrangedLayout({ session, editing }: ShownSpec, selecting: boolean) {
  return selecting || editing ? session?.layout : undefined
}

export function useViewMode({
  dashboardId,
  search,
  shown,
  access: { permissions, provisioned },
  draft,
  gridEditable,
}: Args) {
  const { latest, editing, spec, removing, pinned } = shown
  const content = contentChange(permissions, provisioned)
  const drafted = useShownDraft(draft, search, shown)
  const { kiosk, viewed } = drafted
  const inspected = useInspectedPanel(dashboardId, spec, search.inspect)
  const panelInUrl = editsPanel(search)
  const mayOpenEditor = content !== "none"
  const editingPanel = mayOpenEditor && panelInUrl
  const gridShown = !kiosk && viewed === undefined
  const mayArrange = permissions.edit && !pinned && !removing && gridEditable
  const arranging = mayArrange && gridShown && !panelInUrl
  useOpenLayoutSession(arranging, dashboardId, latest.version, latest.spec)
  const selection = useShownSelection(dashboardId, spec, search.version)
  const selectedId = gridShown ? selection : null
  const tool = useCanvasTool((state) => state.tool)
  const pressArranges = arranging && (tool === "select" || editing)
  const layout = arrangedLayout(shown, arranging && selectedId !== null)
  const dock = useDock(search, {
    layoutEditing: editing,
    inspectable: inspected.panel !== undefined,
    editingPanel,
    selected: selection !== null,
    selectionArranges: selectedId !== null && pressArranges,
  })
  return {
    ...drafted,
    content,
    inspected,
    mayOpenEditor,
    editingPanel,
    detailsBlockedBy: detailsBlockReason({
      pinned,
      editingLayout: editing,
      editingPanel,
    }),
    arranging,
    selectedId,
    tool,
    layout,
    layoutEditable: pressArranges && layout !== undefined,
    dock,
  }
}

export type ViewMode = ReturnType<typeof useViewMode>
