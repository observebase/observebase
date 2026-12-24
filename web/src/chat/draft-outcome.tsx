import { useMemo, type ReactNode } from "react"
import { useQuery, useQueryClient } from "@tanstack/react-query"
import { Link } from "@tanstack/react-router"

import { buttonVariants } from "@/components/ui/button"
import { latestDashboardQuery } from "@/dashboards/queries"
import { useOnDashboard } from "@/dashboards/use-on-dashboard"
import { panelTitles } from "@/history/diff-groups"
import { dashboardLink, proposalLink } from "@/lib/links"
import { cn } from "@/lib/utils"
import { draftOutcome, saveDraftLabel } from "@/observebase/draft"
import { DraftActions } from "@/observebase/draft-actions"
import type { ObservebaseRequest } from "@/observebase/queries"

type DraftRun = Pick<
  ObservebaseRequest,
  "id" | "state" | "dashboard_id" | "allowed_actions"
> & { draft?: ObservebaseRequest["draft"] | undefined }

const linkClass =
  "font-medium text-primary underline-offset-2 outline-none hover:underline focus-visible:ring-2 focus-visible:ring-ring"

function DraftRunActions({
  run,
  dashboardId,
}: {
  run: DraftRun
  dashboardId: string
}) {
  const queryClient = useQueryClient()
  const envelope = useQuery({
    ...latestDashboardQuery(queryClient, dashboardId),
    staleTime: 0,
  }).data
  const titles = useMemo(() => panelTitles(envelope?.version.spec), [envelope])
  const onDashboard = useOnDashboard(dashboardId)
  const draft = envelope?.draft ?? null
  const holds = draft !== null && draft.run_id === run.id
  const saveLabel =
    holds && run.allowed_actions.includes("save_draft")
      ? saveDraftLabel(draft.can_save, envelope?.dashboard.latest_version ?? 0)
      : null
  return (
    <div className="flex flex-wrap items-center gap-1.5 empty:hidden">
      {holds ? (
        <DraftActions
          runId={run.id}
          saveLabel={saveLabel}
          discards={run.allowed_actions.includes("discard_draft")}
          titles={titles}
          size="xs"
        />
      ) : null}
      {onDashboard ? null : (
        <Link
          {...dashboardLink(dashboardId)}
          className={cn(buttonVariants({ variant: "outline", size: "xs" }))}
        >
          Open dashboard
        </Link>
      )}
    </div>
  )
}

export function DraftOutcomeView({
  run,
  mayAct,
}: {
  run: DraftRun
  mayAct: boolean
}) {
  const outcome = draftOutcome(run)
  if (outcome === null) return null
  const dashboardId = run.dashboard_id
  let line: ReactNode
  switch (outcome.kind) {
    case "saved":
      line =
        dashboardId === null || outcome.version === null ? (
          outcome.text
        ) : (
          <Link
            {...dashboardLink(dashboardId)}
            search={{ version: outcome.version }}
            className={linkClass}
          >
            {outcome.text}
          </Link>
        )
      break
    case "proposed":
      line =
        outcome.proposalId === null ? (
          outcome.text
        ) : (
          <Link {...proposalLink(outcome.proposalId)} className={linkClass}>
            {outcome.text}
          </Link>
        )
      break
    default:
      line = outcome.text
  }
  const acts =
    mayAct &&
    dashboardId !== null &&
    (outcome.kind === "open" || outcome.kind === "kept")
  return (
    <div className="flex flex-col gap-2">
      <p className="text-sm leading-[1.55] wrap-anywhere">{line}</p>
      {acts ? <DraftRunActions run={run} dashboardId={dashboardId} /> : null}
    </div>
  )
}
