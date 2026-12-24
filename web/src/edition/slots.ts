import type { ComponentType } from "react"

import type { Principal } from "@/lib/auth"

export type EditionSettingsSection = {
  id: string
  label: string
  shownTo: (principal: Principal) => boolean
  Component: ComponentType
}

export type Edition = {
  SidebarWorkspace?: ComponentType
  RailWorkspace?: ComponentType
  Notice?: ComponentType
  settingsSections?: readonly EditionSettingsSection[]
}
