import { useQueryClient } from "@tanstack/react-query"

import { dashboardKeys } from "@/api/keys"
import { useShortcutsStore } from "@/shortcuts/shortcuts-store"
import { useDashboardShortcuts } from "@/shortcuts/use-dashboard-shortcuts"

import { useCanvasTool } from "./canvas-tools"
import { takesCanvasComments } from "./comment-key"
import { requestFullscreen } from "./kiosk/use-kiosk-fullscreen"
import type { useKioskMode } from "./kiosk/use-kiosk-mode"
import type { DashboardSearch } from "./search"
import { useSelectionStore } from "./selection-store"
import { useConversationShortcuts } from "./use-conversation-shortcuts"
import { usePanelShortcuts } from "./use-panel-shortcuts"
import type { ShownSpec } from "./use-shown-spec"
import type { TimeRange } from "./use-time-range"
import { useTimeShortcuts } from "./use-time-shortcuts"
import type { ViewMode } from "./use-view-mode"

type KioskMode = ReturnType<typeof useKioskMode>

function closeShortcutOf(
  { dock, inspected, viewed, kiosk, tool, selectedId }: ViewMode,
  closeView: () => void,
  leaveKiosk: () => void
): (() => void) | undefined {
  if (dock.inspecting) return inspected.close
  if (viewed !== undefined) return closeView
  if (kiosk) return leaveKiosk
  if (tool !== "select") return () => useCanvasTool.getState().leave("select")
  if (selectedId !== null) return () => useSelectionStore.getState().clear()
  return undefined
}

export function useViewShortcuts({
  dashboardId,
  search,
  shown: { spec, version, editing },
  mode,
  range,
  canComment,
  closeView,
  kioskMode,
}: {
  dashboardId: string
  search: DashboardSearch
  shown: ShownSpec
  mode: ViewMode
  range: TimeRange
  canComment: boolean
  closeView: () => void
  kioskMode: KioskMode
}) {
  const { kiosk, viewed, editingPanel, mayOpenEditor, inspected } = mode
  const queryClient = useQueryClient()
  const setShortcutsOpen = useShortcutsStore((state) => state.setOpen)
  const close = closeShortcutOf(mode, closeView, kioskMode.leave)
  useConversationShortcuts({
    spec,
    canComment,
    editing,
    onCanvas: ({ id, copy }) =>
      takesCanvasComments({
        canComment,
        onTv: kiosk,
        viewing: viewed !== undefined,
        editingPanel: editingPanel && id === search.panel,
        copy,
      }),
  })
  usePanelShortcuts({
    spec,
    search,
    editing,
    mayEdit: mayOpenEditor,
    closeView: viewed === undefined ? null : closeView,
    closeInspect: inspected.close,
  })
  useTimeShortcuts(range)
  useDashboardShortcuts({
    ...(close === undefined ? {} : { close }),
    refresh: () =>
      void queryClient.invalidateQueries({
        queryKey: dashboardKeys.panels(dashboardId, version),
      }),
    ...(kiosk ? {} : { tvMode: () => kioskMode.enter() }),
    ...(kioskMode.offerFullscreen ? { fullscreen: requestFullscreen } : {}),
    help: () => setShortcutsOpen(true),
  })
}
