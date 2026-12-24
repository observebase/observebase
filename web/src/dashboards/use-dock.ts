import { useCallback, useState } from "react"

import { useActivityStacked, useActivityStore } from "@/activity/activity-store"
import { announcePaneOpening } from "@/components/dock/dock-focus"

import {
  arrangingSetsPaneAside,
  dockOf,
  heldPaneOf,
  isSidePanelCard,
} from "./dock"
import type { DashboardSearch } from "./search"
import { usePaneAside } from "./use-pane-aside"

export function useDock(
  search: DashboardSearch,
  {
    layoutEditing,
    inspectable,
    editingPanel,
    selected,
    selectionArranges,
  }: {
    layoutEditing: boolean
    inspectable: boolean
    editingPanel: boolean
    selected: boolean
    selectionArranges: boolean
  }
) {
  const open = useActivityStore((state) => state.open)
  const [specOpen, setSpecOpen] = useState(false)
  const state = { open, layoutEditing, inspectable, specOpen }
  const dock = dockOf(search, state)
  const cardStacked = useActivityStacked(editingPanel)
  const paneAside = usePaneAside(search, {
    arranging: selected || layoutEditing,
    setsAside: selectionArranges && arrangingSetsPaneAside(dock, !cardStacked),
  })
  const openSpec = () => {
    announcePaneOpening()
    setSpecOpen(true)
  }
  const closeSpec = useCallback(() => setSpecOpen(false), [])
  return {
    inspecting: dock === "inspect",
    specOpen,
    specShown: dock === "spec",
    openSpec,
    closeSpec,
    cardView: isSidePanelCard(dock) && !paneAside ? dock : null,
    mountedCard: isSidePanelCard(dock) ? dock : heldPaneOf(search, state),
    cardStacked,
  }
}
