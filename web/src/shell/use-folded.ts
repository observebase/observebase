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
  return useSyncExternalStore(subscribe, read, () => false)
}

export function useSidebarFolded(): boolean {
  const byWidth = useFoldedByWidth()
  const forPanels = useSidebarStore((state) => state.foldedForPanels)
  return byWidth || forPanels
}
