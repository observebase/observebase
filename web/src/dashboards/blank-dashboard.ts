import type { Folder } from "@/folders/queries"
import { isRecord } from "@/lib/parse"
import type { Dashboard, Panel } from "@/spec"

import type { DuplicateTargets } from "./duplicate"
import type { PanelPatch } from "./queries"

const placeholder = {
  id: "how-to-add-panels",
  type: "text",
  title: "Add your first panel",
  content: "No data panels yet.",
} as const

export function blankDashboardSpec(title: string): Dashboard {
  return {
    specVersion: "0",
    title: title.trim(),
    time: { from: "now-1h", to: "now" },
    panels: [{ ...placeholder, gridPos: { x: 0, y: 0, w: 12, h: 6 } }],
  }
}

function isPlaceholder(panel: Panel): boolean {
  return (
    panel.id === placeholder.id &&
    panel.type === placeholder.type &&
    panel.title === placeholder.title &&
    panel.content === placeholder.content
  )
}

export function isBlankDashboard(spec: Dashboard): boolean {
  return spec.panels.length === 1 && spec.panels.every(isPlaceholder)
}

export function withoutPlaceholder(spec: Dashboard): Dashboard {
  return isBlankDashboard(spec) ? { ...spec, panels: [] } : spec
}

export function replacingPlaceholder(
  spec: Dashboard,
  patch: PanelPatch
): PanelPatch {
  if (!isBlankDashboard(spec)) return patch
  return {
    ...patch,
    ...(patch.upsert === undefined
      ? {}
      : { upsert: patch.upsert.map(atTheTop) }),
    delete: [...(patch.delete ?? []), placeholder.id],
  }
}

function atTheTop(panel: Record<string, unknown>): Record<string, unknown> {
  return isRecord(panel.gridPos)
    ? { ...panel, gridPos: { ...panel.gridPos, y: 0 } }
    : panel
}

export function blankDashboardTargets(
  folders: readonly Folder[]
): DuplicateTargets {
  const choices = folders.filter((folder) => folder.permissions.create)
  const initial =
    choices.find((folder) => folder.own) ??
    choices.find((folder) => folder.general) ??
    choices[0]
  return { choices, initial: initial?.id ?? null }
}
