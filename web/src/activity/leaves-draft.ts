import { validateDashboardSearch } from "@/dashboards/search"
import { isRecord } from "@/lib/parse"

function searchOf(search: unknown): Record<string, unknown> {
  return isRecord(search) ? search : {}
}

export type DraftLocation = {
  routeId: string
  params: Record<string, string | undefined>
  search: unknown
}

export function leavesDraft(
  current: DraftLocation,
  next: DraftLocation
): boolean {
  if (
    current.routeId !== next.routeId ||
    current.params.dashboardId !== next.params.dashboardId
  ) {
    return true
  }
  const before = validateDashboardSearch(searchOf(current.search))
  const after = validateDashboardSearch(searchOf(next.search))
  return (
    before.panel !== after.panel ||
    after.edit === undefined ||
    before.version !== after.version
  )
}
