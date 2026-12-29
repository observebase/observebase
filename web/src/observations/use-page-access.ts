import { useState } from "react"
import { useQuery } from "@tanstack/react-query"

import { rcasQuery } from "@/rca/queries"

import type { RcaAction } from "./observation-menu"
import { modesFor, type PageMode } from "./page-mode"
import type { ObservationEnvelope } from "./queries"

export type PageAccess = ReturnType<typeof usePageAccess>

export function usePageAccess({
  observation,
  permissions,
}: ObservationEnvelope) {
  const canWrite = observation.allowed_actions.includes("update")
  const canAdd = permissions.edit || permissions.comment
  const modes = modesFor({ write: canWrite, comment: permissions.comment })
  const [wantedMode, setWantedMode] = useState<PageMode>(modes[0])
  const mode = modes.includes(wantedMode) ? wantedMode : modes[0]
  const isEditing = mode === "editing"
  const canAddHere = isEditing || (mode === "suggesting" && !canWrite && canAdd)
  return {
    canWrite,
    canAdd,
    canAddHere,
    modes,
    mode,
    isEditing,
    setMode: setWantedMode,
  }
}

export function mustMoveToPublish({
  observation,
  folder,
}: ObservationEnvelope): boolean {
  return folder.personal && observation.allowed_actions.includes("move")
}

export function useRcaAction(
  envelope: ObservationEnvelope,
  open: () => void
): RcaAction | null {
  const { observation } = envelope
  const revisions = useQuery(rcasQuery(observation.id))
  if (
    observation.allowed_actions.includes("publish") ||
    mustMoveToPublish(envelope)
  ) {
    return { label: "Publish as RCA", onSelect: open }
  }
  const hasRevisions = (revisions.data?.length ?? 0) > 0
  return hasRevisions ? { label: "RCA revisions", onSelect: open } : null
}
