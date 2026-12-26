import type { ComponentType } from "react"

import type { Principal } from "@/lib/auth"

export type EditionSettingsSection = {
  id: string
  label: string
  shownTo: (principal: Principal) => boolean
  Component: ComponentType
}

type DatasourceUserGroups = {
  Audience: ComponentType<{ uid: string }>
  Picker: ComponentType<{
    uid: string
    chosen: readonly string[] | undefined
    onChoose: (ids: string[] | undefined) => void
  }>
  save: (uid: string, ids: readonly string[]) => Promise<unknown>
}

export type Edition = {
  namesWorkspace?: true
  SidebarWorkspace?: ComponentType
  RailWorkspace?: ComponentType
  Notice?: ComponentType
  datasourceUserGroups?: DatasourceUserGroups
  settingsSections?: readonly EditionSettingsSection[]
}
