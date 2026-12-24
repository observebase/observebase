import { useEffect, type ReactNode } from "react"
import { useQuery, useQueryClient } from "@tanstack/react-query"

import { DashboardPageSkeleton } from "./dashboard-page-skeleton"
import { DashboardView } from "./dashboard-view"
import { useLayoutStore } from "./edit/layout-store"
import { UnsavedChangesGuard } from "./edit/unsaved-changes-guard"
import {
  useDashboardEvents,
  type LiveStatus,
} from "./live/use-dashboard-events"
import { useShownAccess } from "./pending-moves"
import type { DashboardAccess } from "./permissions"
import { dashboardVersionQuery, latestDashboardQuery } from "./queries"
import { usePendingChanges } from "./quick-change"
import { panelEditorShowsNewerVersion, useDashboardSearch } from "./search"

function PinnedDashboardPage({
  dashboardId,
  version,
  latestAccess,
  latestVersion,
  liveStatus,
}: {
  dashboardId: string
  version: number
  latestAccess: DashboardAccess | undefined
  latestVersion: number | undefined
  liveStatus: LiveStatus
}) {
  const pinned = useQuery(dashboardVersionQuery(dashboardId, version))
  if (!pinned.data) return <DashboardPageSkeleton />
  return (
    <DashboardView
      dashboardId={dashboardId}
      envelope={pinned.data}
      access={latestAccess ?? pinned.data.dashboard}
      latestVersion={latestVersion ?? pinned.data.version.version}
      liveStatus={liveStatus}
    />
  )
}

export function DashboardPage({ dashboardId }: { dashboardId: string }) {
  const search = useDashboardSearch()
  const queryClient = useQueryClient()
  const latest = useQuery(latestDashboardQuery(queryClient, dashboardId))
  const latestVersion = latest.data?.dashboard.latest_version
  const access = useShownAccess(dashboardId, latest.data?.dashboard)
  const changes = usePendingChanges(dashboardId)
  const { status: liveStatus } = useDashboardEvents(dashboardId, {
    pinnedVersion: search.version,
    toastVersions: !panelEditorShowsNewerVersion(search),
  })
  useEffect(() => () => useLayoutStore.getState().end(), [dashboardId])
  let content: ReactNode
  if (search.version !== undefined) {
    content = (
      <PinnedDashboardPage
        dashboardId={dashboardId}
        version={search.version}
        latestAccess={access}
        latestVersion={latestVersion}
        liveStatus={liveStatus}
      />
    )
  } else if (!latest.data || !access) {
    content = <DashboardPageSkeleton />
  } else {
    content = (
      <DashboardView
        dashboardId={dashboardId}
        envelope={latest.data}
        changes={changes}
        access={access}
        latestVersion={latestVersion ?? latest.data.version.version}
        liveStatus={liveStatus}
        draft={latest.data.draft ?? null}
      />
    )
  }
  return (
    <>
      <UnsavedChangesGuard />
      {content}
    </>
  )
}
