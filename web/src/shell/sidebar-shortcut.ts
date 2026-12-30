export const sidebarChordKey = "\\"

export const sidebarKeyShortcuts = "Meta+Backslash Control+Backslash"

export type SidebarShortcut = "collapse" | "expand" | "none"

export function sidebarShortcut(state: {
  phone: boolean
  collapsed: boolean
}): SidebarShortcut {
  if (state.phone) return "none"
  return state.collapsed ? "expand" : "collapse"
}
