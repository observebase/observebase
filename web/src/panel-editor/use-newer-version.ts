import { useEffect, useMemo, useRef, type RefObject } from "react"
import { useQuery, useQueryClient } from "@tanstack/react-query"

import { asDashboardSpec, latestDashboardQuery } from "@/dashboards/queries"
import { findPanel } from "@/spec"

import { overlappingChanges } from "./changes"
import { isEditablePanel, type EditorDraft } from "./draft"
import type { EditorTarget } from "./editor-target"
import { newerVersionAuthor } from "./newer-version-notice"
import { type Problem } from "./save-problem"

function focusIsFree() {
  const active = document.activeElement
  return !active || active === document.body
}

function newerThanDraft(
  draft: EditorDraft,
  known: number,
  problem: Problem | null
): number {
  return Math.max(
    known > draft.baseVersion ? known : 0,
    problem?.kind === "conflict" ? problem.latest : 0
  )
}

export function useNewerVersion({
  target,
  version,
  draft,
  problem,
  saving,
  readOnly,
  noticeRef,
}: {
  target: EditorTarget
  version: number
  draft: EditorDraft
  problem: Problem | null
  saving: boolean
  readOnly: boolean
  noticeRef: RefObject<HTMLDivElement | null>
}) {
  const queryClient = useQueryClient()
  const { dashboardId, latestVersion } =
    target.kind === "dashboard"
      ? target
      : { dashboardId: null, latestVersion: version }
  const newer = saving
    ? 0
    : newerThanDraft(draft, Math.max(version, latestVersion), problem)
  const conflicted = problem?.kind === "conflict"
  const newestBody = useQuery({
    ...latestDashboardQuery(queryClient, dashboardId ?? ""),
    enabled: dashboardId !== null && newer > 0 && !readOnly,
  }).data
  const newestPanel =
    newestBody && newestBody.version.version >= newer
      ? findPanel(asDashboardSpec(newestBody.version.spec), draft.panel.id)
          ?.panel
      : undefined
  const newerAuthor = newerVersionAuthor(newestBody, newer)
  const overlaps = useMemo(
    () =>
      newestPanel && isEditablePanel(newestPanel)
        ? overlappingChanges(draft.base, draft.panel, newestPanel)
        : [],
    [newestPanel, draft.base, draft.panel]
  )
  const hadNewer = useRef(false)
  useEffect(() => {
    if (conflicted) noticeRef.current?.focus()
  }, [conflicted, noticeRef])
  useEffect(() => {
    if (newer > 0 && !hadNewer.current && !conflicted && focusIsFree()) {
      noticeRef.current?.focus()
    }
    hadNewer.current = newer > 0
  }, [newer, conflicted, noticeRef])

  return {
    newer,
    shownVersion: newestBody?.version.version ?? newer,
    author: newerAuthor,
    overlaps,
  }
}
