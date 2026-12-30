import { useSyncExternalStore } from "react"

import { useSidebarStore } from "./sidebar-store"

const foldBelow = 1200
const query = `(max-width: ${foldBelow - 1}px)`

function subscribe(onChange: () => void) {
  const list = window.matchMedia(query)
  list.addEventListener("change", onChange)
  return () => list.removeEventListener("change", onChange)
}

function read() {
  return window.matchMedia(query).matches
}

export function useFoldedByWidth(): boolean {
  const tooNarrow = useSyncExternalStore(subscribe, read, () => false)
  const heldOpen = useSidebarStore((state) => state.heldOpen)
  return tooNarrow && !heldOpen
}

export function useSidebarFolded(): boolean {
  const byWidth = useFoldedByWidth()
  const forPanels = useSidebarStore(
    (state) => state.panelFolds > 0 && !state.heldOpen
  )
  return byWidth || forPanels
}
