import { useEffect, type RefObject } from "react"

import { isModChord } from "@/lib/shortcuts"
import { narrowQuery } from "@/lib/use-narrow"

import { sidebarChordKey, sidebarShortcut } from "./sidebar-shortcut"
import { useSidebarStore } from "./sidebar-store"

export function useSidebarShortcut(
  toggle: RefObject<HTMLButtonElement | null>,
  folded: boolean
) {
  useEffect(() => {
    function onKeyDown(event: KeyboardEvent) {
      if (!isModChord(event, sidebarChordKey)) return
      event.preventDefault()
      const { collapsed, expand, collapse } = useSidebarStore.getState()
      const action = sidebarShortcut({
        phone: window.matchMedia(narrowQuery).matches,
        collapsed: collapsed || folded,
      })
      if (action === "expand") expand(folded)
      if (action !== "collapse") return
      const nav = toggle.current?.closest("nav")
      if (nav?.contains(document.activeElement)) {
        toggle.current?.focus({ preventScroll: true })
      }
      collapse()
    }
    window.addEventListener("keydown", onKeyDown)
    return () => window.removeEventListener("keydown", onKeyDown)
  }, [folded, toggle])
}
