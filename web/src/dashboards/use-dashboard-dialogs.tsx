import { useState } from "react"
import { useQuery, useQueryClient } from "@tanstack/react-query"
import { useNavigate } from "@tanstack/react-router"

import { foldersQuery } from "@/folders/queries"

import { DeleteDashboardDialog } from "./delete-dashboard-dialog"
import { toastDashboardDeleted } from "./deleted-toast"
import { duplicateTargets } from "./duplicate"
import { DuplicateDashboardDialog } from "./duplicate-dashboard-dialog"
import { DetailsDialog } from "./edit/details-dialog"
import { findMoreMenuButton } from "./edit/layout-store"
import {
  asDashboardSpec,
  forgetDashboard,
  type DashboardEnvelope,
} from "./queries"

export function useDashboardDialogs({
  dashboardId,
  envelope,
  title,
  latestVersion,
}: {
  dashboardId: string
  envelope: DashboardEnvelope
  title: string
  latestVersion: number
}) {
  const [detailsOpen, setDetailsOpen] = useState(false)
  const [deleting, setDeleting] = useState(false)
  const [duplicating, setDuplicating] = useState(false)
  const folders = useQuery(foldersQuery()).data ?? []
  const targets = duplicateTargets(folders, envelope.dashboard.folder.id)
  const navigate = useNavigate()
  const queryClient = useQueryClient()
  const dialogs = (
    <>
      <DetailsDialog
        dashboardId={dashboardId}
        spec={asDashboardSpec(envelope.version.spec)}
        folder={envelope.dashboard.folder}
        folders={folders}
        open={detailsOpen}
        onOpenChange={setDetailsOpen}
        finalFocus={() => findMoreMenuButton() ?? true}
      />
      <DuplicateDashboardDialog
        source={{
          id: dashboardId,
          title,
          version: latestVersion,
        }}
        targets={targets}
        open={duplicating}
        onOpenChange={setDuplicating}
        finalFocus={() => findMoreMenuButton() ?? true}
      />
      <DeleteDashboardDialog
        dashboard={{
          id: dashboardId,
          title,
          versions: latestVersion,
        }}
        open={deleting}
        onOpenChange={setDeleting}
        finalFocus={() => findMoreMenuButton() ?? true}
        onDeleted={async (alreadyGone) => {
          toastDashboardDeleted(
            queryClient,
            { id: dashboardId, title },
            alreadyGone
          )
          await navigate({ to: "/dashboards", ignoreBlocker: true })
          forgetDashboard(queryClient, dashboardId)
        }}
      />
    </>
  )
  return {
    dialogs,
    editDetails: () => setDetailsOpen(true),
    duplicate: targets.choices.length > 0 ? () => setDuplicating(true) : null,
    deleteDashboard: () => setDeleting(true),
  }
}
