import { Link } from "@tanstack/react-router"

import { buttonVariants } from "@/components/ui/button"
import { useOnDashboard } from "@/dashboards/use-on-dashboard"
import { dashboardLink } from "@/lib/links"
import { cn } from "@/lib/utils"
import { savedDashboardOf, type RunFacts } from "@/observebase/run-page"

export function OpenSavedDashboard({
  run,
  size,
  className,
}: {
  run: Pick<RunFacts, "result_kind" | "result_version" | "dashboard_id">
  size: "xs" | "sm"
  className?: string
}) {
  const dashboardId = savedDashboardOf(run)
  const onDashboard = useOnDashboard(dashboardId ?? "")
  if (dashboardId === null || onDashboard) return null
  return (
    <Link
      {...dashboardLink(dashboardId)}
      className={cn(buttonVariants({ variant: "outline", size }), className)}
    >
      Open dashboard
    </Link>
  )
}
