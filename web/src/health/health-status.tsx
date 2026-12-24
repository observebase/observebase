import { useId } from "react"
import { Link } from "@tanstack/react-router"
import { LoaderCircleIcon } from "lucide-react"

import { StatusLabel } from "@/components/status-label"
import {
  DropdownMenuItem,
  DropdownMenuLinkItem,
} from "@/components/ui/dropdown-menu"
import { versionChangesSearch } from "@/history/search"

import { CheckLine } from "./check-line"
import {
  awaitsRecheck,
  dashboardProblems,
  groupProblems,
  healthyLabel,
  isHealthy,
  kindLabels,
  kindTones,
  problemText,
  recheckPendingText,
  repairAction,
  repairLabel,
  type HealthItem,
  type HealthProblem,
  type RepairAction,
} from "./health-labels"
import { useDashboardHealth } from "./use-dashboard-health"

const rowClass = "px-1.5 py-1 text-13"

function Checked({ item }: { item: HealthItem }) {
  return (
    <p className="px-1.5 text-xs text-muted-foreground">
      <CheckLine item={item} />
    </p>
  )
}

function ProblemRows({ problems }: { problems: readonly HealthProblem[] }) {
  return (
    <ul className="flex flex-col gap-1.5 px-1.5 py-1">
      {groupProblems(problems).map((group) => {
        const text = problemText(group)
        return (
          <li
            key={JSON.stringify([group.kind, group.message])}
            className="flex flex-col items-start gap-0.5 text-13"
          >
            <StatusLabel tone={kindTones[group.kind]}>
              <span className="font-medium">{kindLabels[group.kind]}</span>
            </StatusLabel>
            {group.subjects.length === 0 ? null : (
              <span className="text-xs wrap-anywhere text-muted-foreground">
                {group.subjects.join(" · ")}
              </span>
            )}
            {text === null ? null : (
              <span className="text-xs wrap-anywhere text-muted-foreground">
                {text}
              </span>
            )}
          </li>
        )
      })}
    </ul>
  )
}

function RepairItem({
  label,
  disabledReason,
  pending,
  onRepair,
}: {
  label: string
  disabledReason: string | null
  pending: boolean
  onRepair: () => void
}) {
  const reasonId = useId()
  return (
    <DropdownMenuItem
      disabled={disabledReason !== null || pending}
      aria-busy={pending}
      aria-describedby={disabledReason === null ? undefined : reasonId}
      title={disabledReason ?? undefined}
      closeOnClick={false}
      onClick={onRepair}
      className="flex-col items-start gap-0"
    >
      <span className="flex items-center gap-2">
        {pending ? (
          <LoaderCircleIcon
            aria-hidden="true"
            className="motion-safe:animate-spin"
          />
        ) : null}
        {label}
      </span>
      {disabledReason === null ? null : (
        <span id={reasonId} className="max-w-56 text-xs text-muted-foreground">
          {disabledReason}
        </span>
      )}
    </DropdownMenuItem>
  )
}

function RepairState({ action }: { action: RepairAction }) {
  switch (action.kind) {
    case "queued":
      return (
        <p className={rowClass}>
          <StatusLabel tone="running">Repair queued</StatusLabel>
        </p>
      )
    case "running":
      return (
        <p className={rowClass}>
          <StatusLabel tone="running">Repairing</StatusLabel>
        </p>
      )
    case "proposed":
      return (
        <p className={rowClass}>
          <StatusLabel tone="none">Repair proposed</StatusLabel>
        </p>
      )
    case "repaired":
      return (
        <p className={rowClass}>
          <StatusLabel tone="ok">Repaired</StatusLabel>
        </p>
      )
    case "failed":
      return (
        <p className={`${rowClass} flex flex-col items-start gap-1`}>
          <StatusLabel tone="critical">Repair failed</StatusLabel>
          {action.error === null ? null : (
            <span className="max-w-64 text-xs wrap-anywhere text-muted-foreground">
              {action.error}
            </span>
          )}
        </p>
      )
    case "repair":
    case "open":
      return null
  }
}

function RepairActions({
  item,
  action,
  label,
  pending,
  onRepair,
  blockedReason,
}: {
  item: HealthItem
  action: RepairAction
  label: string
  pending: boolean
  onRepair: () => void
  blockedReason: string | null
}) {
  if (action.kind === "repaired") {
    return (
      <DropdownMenuLinkItem
        render={
          <Link
            to="/d/$dashboardId/versions"
            params={{ dashboardId: item.id }}
            search={versionChangesSearch(action.version)}
          />
        }
      >
        See changes
      </DropdownMenuLinkItem>
    )
  }
  if (
    action.kind === "repair" ||
    (action.kind === "failed" && action.canRetry)
  ) {
    return (
      <RepairItem
        label={label}
        disabledReason={action.disabledReason ?? blockedReason}
        pending={pending}
        onRepair={onRepair}
      />
    )
  }
  return null
}

export function HealthStatus({
  dashboardId,
  blockedReason,
  textId,
}: {
  dashboardId: string
  blockedReason: string | null
  textId: string
}) {
  const { item, agentAvailable, repair, pending } =
    useDashboardHealth(dashboardId)
  if (item === null) return null
  const problems = dashboardProblems(item)
  const awaiting = awaitsRecheck(item)
  if (isHealthy(item)) {
    return (
      <div id={textId}>
        <p className={rowClass}>
          <StatusLabel tone="ok">{healthyLabel}</StatusLabel>
        </p>
        <Checked item={item} />
      </div>
    )
  }
  if (problems.length === 0 && item.repair === null && !awaiting) return null
  const action = repairAction(item, agentAvailable)
  return (
    <>
      <div id={textId}>
        {awaiting ? <p className={rowClass}>{recheckPendingText}</p> : null}
        <Checked item={item} />
        <ProblemRows problems={problems} />
        <RepairState action={action} />
      </div>
      <RepairActions
        item={item}
        action={action}
        label={repairLabel(problems)}
        pending={pending}
        onRepair={() => repair()}
        blockedReason={blockedReason}
      />
    </>
  )
}
