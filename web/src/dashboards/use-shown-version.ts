import { useLayoutEffect, useMemo } from "react"

import type { Dashboard } from "@/spec"

import { useIsDirty, useLayoutStore } from "./edit/layout-store"
import { asDashboardSpec, type DashboardEnvelope } from "./queries"

function useLayoutSession(dashboardId: string) {
  return useLayoutStore((state) =>
    state.session?.dashboardId === dashboardId ? state.session : null
  )
}

export function useShownVersion(
  dashboardId: string,
  envelope: DashboardEnvelope,
  pinned: boolean
) {
  const { version, spec: raw } = envelope.version
  const latest = useMemo(
    () => ({ version, spec: asDashboardSpec(raw) }),
    [version, raw]
  )
  const session = useLayoutSession(dashboardId)
  const layoutDirty = useIsDirty()
  const editing = session !== null && !pinned && layoutDirty
  return {
    latest,
    session,
    editing,
    version: editing ? session.baseVersion : latest.version,
    savedSpec: editing ? session.baseSpec : latest.spec,
  }
}

export function useOpenLayoutSession(
  arranging: boolean,
  dashboardId: string,
  version: number,
  spec: Dashboard
) {
  const ensure = useLayoutStore((state) => state.ensure)
  const open = useLayoutSession(dashboardId) !== null
  useLayoutEffect(() => {
    if (arranging) ensure(dashboardId, version, spec)
  }, [arranging, open, ensure, dashboardId, version, spec])
}
