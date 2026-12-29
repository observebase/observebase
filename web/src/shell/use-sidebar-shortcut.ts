import { useEffect, useRef, type RefObject } from "react"

import { isModChord } from "@/lib/shortcuts"
import { narrowQuery } from "@/lib/use-narrow"

import { sidebarChordKey, sidebarShortcut } from "./sidebar-shortcut"
import { useSidebarStore } from "./sidebar-store"

export function useSidebarShortcut(
  toggle: RefObject<HTMLButtonElement | null>,
  forced: boolean
) {
  const focusedBefore = useRef<HTMLElement | null>(null)
  useEffect(() => {
    function keepFocusOutOfPanel(next: HTMLElement | null) {
      const nav = toggle.current?.closest("nav")
      if (nav?.contains(document.activeElement)) {
        next?.focus({ preventScroll: true })
      }
    }

    function onKeyDown(event: KeyboardEvent) {
      if (event.key === "Escape") focusedBefore.current = null
      if (!isModChord(event, sidebarChordKey)) return
      event.preventDefault()
      const { collapsed, peeking, setCollapsed, setPeeking } =
        useSidebarStore.getState()
      const action = sidebarShortcut({
        phone: window.matchMedia(narrowQuery).matches,
        forced,
        collapsed,
        peeking,
      })
      if (action === "collapse") {
        keepFocusOutOfPanel(toggle.current)
        setCollapsed(true)
      } else if (action === "expand") setCollapsed(false)
      else if (action === "peek") {
        focusedBefore.current =
          document.activeElement instanceof HTMLElement
            ? document.activeElement
            : null
        setPeeking(true)
        toggle.current?.focus({ preventScroll: true })
      } else if (action === "close") {
        keepFocusOutOfPanel(focusedBefore.current ?? toggle.current)
        focusedBefore.current = null
        setPeeking(false)
      }
    }
    window.addEventListener("keydown", onKeyDown)
    return () => window.removeEventListener("keydown", onKeyDown)
  }, [forced, toggle])
}
