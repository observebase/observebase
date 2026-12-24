import { dashboardKeys } from "@/api/keys"
import { useLiveInvalidation } from "@/live/use-live-invalidation"

const listChangeTypes = [
  "dashboard.created",
  "dashboard.deleted",
  "dashboard.moved",
  "dashboard.version_created",
  "dashboard.restored",
] as const

export function useDashboardListLive() {
  useLiveInvalidation(listChangeTypes, [
    dashboardKeys.list(),
    dashboardKeys.titles(),
  ])
}
