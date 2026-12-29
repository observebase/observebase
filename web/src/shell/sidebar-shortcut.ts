export const sidebarChordKey = "\\"

export const sidebarKeyShortcuts = "Meta+Backslash Control+Backslash"

export type SidebarShortcut = "collapse" | "expand" | "peek" | "close" | "none"

export function sidebarShortcut(state: {
  phone: boolean
  forced: boolean
  collapsed: boolean
  peeking: boolean
}): SidebarShortcut {
  if (state.phone) return "none"
  if (state.forced) return state.peeking ? "close" : "peek"
  return state.collapsed ? "expand" : "collapse"
}
