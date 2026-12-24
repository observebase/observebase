import { closeInboxIfOpen } from "@/inbox/inbox-panel-store"
import { isEditablePanel } from "@/panel-editor/draft"
import {
  shortcutPanelId,
  useDashboardShortcuts,
} from "@/shortcuts/use-dashboard-shortcuts"
import type { Dashboard } from "@/spec"

import { editPanelQuery } from "./panel-actions"
import { inspectablePanelOf, layoutPanelOf } from "./panel-lookup"
import { useSetDashboardSearch, type DashboardSearch } from "./search"

export function usePanelShortcuts({
  spec,
  search,
  editing,
  mayEdit,
  closeView,
  closeInspect,
}: {
  spec: Dashboard
  search: DashboardSearch
  editing: boolean
  mayEdit: boolean
  closeView: (() => void) | null
  closeInspect: () => void
}) {
  const setSearch = useSetDashboardSearch()
  const shortcutPanel = () =>
    layoutPanelOf(spec, shortcutPanelId() ?? undefined)
  useDashboardShortcuts({
    view: () => {
      if (closeView !== null) {
        closeView()
        return
      }
      const panel = shortcutPanel()
      if (panel && !editing) {
        setSearch((state) => ({ ...state, viewPanel: panel.id }))
      }
    },
    ...(mayEdit && !editing
      ? {
          edit: () => {
            const panel = shortcutPanel()
            if (!panel || !isEditablePanel(panel)) return
            editPanelQuery(setSearch, panel.id)
          },
        }
      : {}),
    inspect: () => {
      const panel = inspectablePanelOf(spec, shortcutPanelId() ?? undefined)
      if (!panel || editing) return
      if (closeInboxIfOpen() && panel.id === search.inspect) return
      if (panel.id === search.inspect) {
        closeInspect()
        return
      }
      setSearch((state) => ({
        ...state,
        edit: undefined,
        share: false,
        inspect: panel.id,
        inspectTab: undefined,
      }))
    },
  })
}
