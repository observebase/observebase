import { useMemo } from "react"

import { allPanels } from "@/spec"

import type { DashboardEnvelope } from "./queries"
import { withChanges, type PendingChanges } from "./quick-change"
import { unverifiedReasons } from "./unverified"
import { useShownVersion } from "./use-shown-version"

export function useShownSpec(
  dashboardId: string,
  envelope: DashboardEnvelope,
  changes: PendingChanges,
  pinned: boolean
) {
  const { latest, session, editing, version, savedSpec } = useShownVersion(
    dashboardId,
    envelope,
    pinned
  )
  const spec = useMemo(
    () => withChanges(savedSpec, changes),
    [savedSpec, changes]
  )
  const unverified = useMemo(
    () =>
      unverifiedReasons(envelope.version.unverified, latest.version, version),
    [envelope.version.unverified, latest.version, version]
  )
  return {
    latest,
    session,
    editing,
    version,
    savedSpec,
    spec,
    removing: allPanels(spec).length < allPanels(savedSpec).length,
    unverified,
    pinned,
  }
}

export type ShownSpec = ReturnType<typeof useShownSpec>
