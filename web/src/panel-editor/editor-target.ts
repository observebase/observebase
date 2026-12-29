import type { PanelPatch } from "@/dashboards/queries"

import type { EditablePanel } from "./draft"

export type PanelsSave = {
  patch: PanelPatch
  summary: string
  parent_version: number
  propose: boolean
  acceptEmpty: boolean
}

export type DashboardTarget = {
  kind: "dashboard"
  dashboardId: string
  latestVersion: number
  adding: boolean
  propose: boolean
  deleted: boolean
  save: (input: PanelsSave) => Promise<unknown>
}

export type BlockTarget = {
  kind: "block"
  observationId: string
  blockId: string | null
  saveLabel: string
  outcome: string | null
  save: (panel: EditablePanel) => Promise<unknown>
}

export type EditorTarget = DashboardTarget | BlockTarget
