import { useMatches } from "@tanstack/react-router"

const dashboardViewPath = "/d/$dashboardId/{-$slug}"

export function useOnDashboard(dashboardId: string): boolean {
  return useMatches({
    select: (matches) =>
      matches.some(
        (match) =>
          match.fullPath === dashboardViewPath &&
          "dashboardId" in match.params &&
          match.params.dashboardId === dashboardId
      ),
  })
}
