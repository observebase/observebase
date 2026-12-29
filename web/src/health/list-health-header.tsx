import { useEffect, useRef, useState } from "react"
import { useQuery, useQueryClient } from "@tanstack/react-query"
import { useRouteContext } from "@tanstack/react-router"
import { RefreshCwIcon } from "lucide-react"
import { toast } from "sonner"

import { loadProblemText } from "@/api/errors"
import { dashboardKeys } from "@/api/keys"
import { RelativeTime } from "@/components/relative-time"
import {
  DropdownMenuItem,
  DropdownMenuShortcut,
} from "@/components/ui/dropdown-menu"
import { roleAtLeast } from "@/lib/roles"

import {
  lastRunProblem,
  summaryLabels,
  type HealthJob,
  type HealthSummary,
  type RunRequest,
} from "./health-labels"
import { healthSummaryQuery, useRunHealth } from "./queries"
import { SummaryLine } from "./summary-line"

export type ListHealth = {
  summary: HealthSummary | null
  job: HealthJob
  admin: boolean
  starting: boolean
  start: () => void
}

export function useListHealth(folderId: string | null): ListHealth | null {
  const { principal } = useRouteContext({ from: "/_authed" })
  const queryClient = useQueryClient()
  const [run, setRun] = useState<RunRequest | null>(null)
  const health = useQuery(healthSummaryQuery(folderId, run)).data
  const runHealth = useRunHealth()
  const job = health?.job
  const finishedAt = job?.last_finished_at
  const seenFinish = useRef<string | null | undefined>(undefined)

  useEffect(() => {
    if (finishedAt === undefined) return
    const previous = seenFinish.current
    seenFinish.current = finishedAt
    if (previous !== undefined && previous !== finishedAt) {
      void queryClient.invalidateQueries({ queryKey: dashboardKeys.list() })
    }
  }, [finishedAt, queryClient])

  if (health === undefined || job === undefined) return null
  return {
    summary: health.summary,
    job,
    admin: roleAtLeast(principal.role, "admin"),
    starting: runHealth.isPending,
    start: () => {
      const previousStart = job.last_started_at ?? null
      runHealth.mutate(undefined, {
        onSuccess: () => {
          setRun({ previousStart, at: Date.now() })
          toast.success("Health run started")
        },
        onError: (error) => toast.error(loadProblemText(error)),
      })
    },
  }
}

export function HealthCheckItem({ health }: { health: ListHealth | null }) {
  if (health === null || !health.admin) return null
  return (
    <DropdownMenuItem
      disabled={health.job.running || health.starting}
      onClick={health.start}
    >
      <RefreshCwIcon aria-hidden="true" />
      Check dashboards now
      <DropdownMenuShortcut>
        {health.job.last_finished_at == null ? (
          "Not checked yet"
        ) : (
          <>
            Checked <RelativeTime iso={health.job.last_finished_at} />
          </>
        )}
      </DropdownMenuShortcut>
    </DropdownMenuItem>
  )
}

export function ListHealthSummary({ health }: { health: ListHealth | null }) {
  if (health === null) return null
  const { summary, job } = health
  const labels = summary === null ? [] : summaryLabels(summary)
  const problem = lastRunProblem(job)
  if (labels.length === 0 && problem === null && !job.running) return null
  return <SummaryLine summary={summary} job={job} />
}
