import { useMemo } from "react"
import {
  useMutationState,
  useQuery,
  type Mutation,
} from "@tanstack/react-query"

import { dashboardKeys } from "@/api/keys"
import { foldersQuery, type Folder } from "@/folders/queries"

import type { DashboardSummary } from "./dashboard-columns"
import type { DashboardAccess } from "./permissions"
import type { DashboardMove } from "./queries"

type PendingMoves = readonly (DashboardMove | undefined)[]

const noDashboards: DashboardSummary[] = []

function usePendingMoves(): PendingMoves {
  return useMutationState({
    filters: { mutationKey: dashboardKeys.moves(), status: "pending" },
    select: (mutation: Mutation<unknown, Error, DashboardMove>) =>
      mutation.state.variables,
  })
}

function movingTo(
  moves: PendingMoves,
  folders: readonly Folder[],
  dashboard: { id: string; folder: { id: string } }
): Folder | undefined {
  const move = moves.findLast((pending) => pending?.id === dashboard.id)
  return move === undefined || move.folderId === dashboard.folder.id
    ? undefined
    : folders.find((folder) => folder.id === move.folderId)
}

export function listWithMoves(
  listed: DashboardSummary[],
  folders: Folder[] | undefined,
  moves: PendingMoves,
  onlyFolder: string | undefined
): {
  dashboards: DashboardSummary[]
  folders: Folder[] | undefined
  left: number
} {
  if (moves.length === 0 || folders === undefined) {
    return { dashboards: listed, folders, left: 0 }
  }
  const counts = new Map(
    folders.map((folder) => [folder.id, folder.dashboard_count])
  )
  const count = (folderId: string, by: number) =>
    counts.set(folderId, (counts.get(folderId) ?? 0) + by)
  const dashboards = listed.flatMap((dashboard) => {
    const folder = movingTo(moves, folders, dashboard)
    if (folder === undefined) return [dashboard]
    count(dashboard.folder.id, -1)
    count(folder.id, 1)
    return onlyFolder === undefined || onlyFolder === folder.id
      ? [{ ...dashboard, folder }]
      : []
  })
  return {
    dashboards,
    folders: folders.map((folder) => ({
      ...folder,
      dashboard_count: counts.get(folder.id) ?? folder.dashboard_count,
    })),
    left: listed.length - dashboards.length,
  }
}

export function useListWithMoves(
  listed: DashboardSummary[] = noDashboards,
  folders: Folder[] | undefined,
  onlyFolder: string | undefined
) {
  const moves = usePendingMoves()
  return useMemo(
    () => listWithMoves(listed, folders, moves, onlyFolder),
    [listed, folders, moves, onlyFolder]
  )
}

export function useShownAccess(
  id: string,
  access: DashboardAccess | undefined
): DashboardAccess | undefined {
  const moves = usePendingMoves()
  const folders = useQuery(foldersQuery()).data
  return useMemo(() => {
    if (access === undefined) return undefined
    const folder = movingTo(moves, folders ?? [], { id, folder: access.folder })
    return folder === undefined ? access : { ...access, folder }
  }, [moves, folders, id, access])
}
