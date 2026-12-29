import { useEffect } from "react"

import { isModChord } from "@/lib/shortcuts"
import { narrowQuery } from "@/lib/use-narrow"

import { sidebarChordKey, sidebarShortcut } from "./sidebar-shortcut"
import { useSidebarStore } from "./sidebar-store"
import { useSidebarFolded } from "./use-folded"

export function useSidebarShortcut() {
  const forced = useSidebarFolded()
  useEffect(() => {
    function onKeyDown(event: KeyboardEvent) {
      if (!isModChord(event, sidebarChordKey)) return
      event.preventDefault()
      const { collapsed, sheetOpen, setCollapsed, setSheetOpen } =
        useSidebarStore.getState()
      const action = sidebarShortcut({
        phone: window.matchMedia(narrowQuery).matches,
        forced,
        collapsed,
        sheetOpen,
      })
      if (action === "collapse") setCollapsed(true)
      else if (action === "expand") setCollapsed(false)
      else if (action === "open-sheet") setSheetOpen(true)
    }
    window.addEventListener("keydown", onKeyDown)
    return () => window.removeEventListener("keydown", onKeyDown)
  }, [forced])
  useEffect(() => {
    if (!forced) useSidebarStore.getState().setSheetOpen(false)
  }, [forced])
}
