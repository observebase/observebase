import { useEffect, useState } from "react"
import * as z from "zod/mini"

import { sessionEnded } from "@/lib/auth"
import { parseJson } from "@/lib/parse"

import { panelChanges, rebasePanel } from "./changes"
import type { EditablePanel, EditorDraft } from "./draft"

type Backup = { base: EditablePanel; panel: EditablePanel }

function keyOf(dashboardId: string, panelId: string): string {
  return `observebase-panel-draft:${dashboardId}:${panelId}`
}

const panelId = z.looseObject({ id: z.string() })

function backupOf(id: string) {
  const panel = z.custom<EditablePanel>(
    (value) => z.safeParse(panelId, value).data?.id === id
  )
  return z.object({ base: panel, panel })
}

function readBackup(
  storage: Pick<Storage, "getItem">,
  dashboardId: string,
  panelId: string
): Backup | null {
  try {
    const stored = parseJson(
      backupOf(panelId),
      storage.getItem(keyOf(dashboardId, panelId)),
      null
    )
    if (stored === null) return null
    return panelChanges(stored.base, stored.panel).length > 0
      ? { base: stored.base, panel: stored.panel }
      : null
  } catch {
    return null
  }
}

function sessionStore(): Storage | null {
  try {
    return sessionStorage
  } catch {
    return null
  }
}

function forgetBackup(dashboardId: string, panelId: string) {
  if (sessionEnded()) return
  try {
    sessionStore()?.removeItem(keyOf(dashboardId, panelId))
  } catch {
    return
  }
}

export function restoreBackup(
  backup: Backup,
  current: EditablePanel
): EditablePanel {
  return rebasePanel(backup.base, backup.panel, current)
}

export function useDraftBackup(
  dashboardId: string,
  draft: EditorDraft,
  dirty: boolean
) {
  const panelId = draft.base.id
  const [kept, setKept] = useState<Backup | null>(() => {
    const store = sessionStore()
    return store ? readBackup(store, dashboardId, panelId) : null
  })
  useEffect(() => {
    if (!dirty) return
    try {
      sessionStore()?.setItem(
        keyOf(dashboardId, panelId),
        JSON.stringify({ base: draft.base, panel: draft.panel })
      )
    } catch {
      return
    }
    return () => forgetBackup(dashboardId, panelId)
  }, [dashboardId, panelId, dirty, draft.base, draft.panel])
  useEffect(
    () => () => forgetBackup(dashboardId, panelId),
    [dashboardId, panelId]
  )
  function drop() {
    setKept(null)
    forgetBackup(dashboardId, panelId)
  }
  return { kept: dirty ? null : kept, drop }
}
