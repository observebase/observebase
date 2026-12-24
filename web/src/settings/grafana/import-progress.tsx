import type { ReactNode } from "react"
import { Link } from "@tanstack/react-router"
import { ChevronRightIcon, LoaderCircleIcon } from "lucide-react"
import { toast } from "sonner"

import { ApiError } from "@/api/errors"
import { StatusLabel, type StatusTone } from "@/components/status-label"
import { Button } from "@/components/ui/button"
import { Count } from "@/components/ui/count"
import { Skeleton } from "@/components/ui/skeleton"
import { importedFilter } from "@/health/health-labels"
import { couldNotLoad } from "@/lib/copy"
import { dashboardLink } from "@/lib/links"
import { SettingsCard, SettingsProblem } from "@/settings/settings-card"

import { grafanaProblemText } from "./connection-problems"
import { useCancelImport, useImportSync, type GrafanaImport } from "./queries"
import { groupResults, type GrafanaImportResult } from "./results"

type Props = { connectionId: string; syncId: string }

const title = "Import progress"

const statuses: Record<
  GrafanaImport["status"],
  { tone: StatusTone; label: string }
> = {
  running: { tone: "running", label: "Importing" },
  finished: { tone: "ok", label: "Finished" },
  failed: { tone: "critical", label: "Failed" },
  canceled: { tone: "warning", label: "Stopped" },
}

export function ImportProgress({ connectionId, syncId }: Props) {
  const query = useImportSync(connectionId, syncId)

  if (query.isError && query.data === undefined) {
    const forgotten =
      query.error instanceof ApiError && query.error.status === 404
    return (
      <SettingsCard title={title}>
        {forgotten ? (
          <p className="px-4 py-3 text-13 text-muted-foreground">
            This import is no longer tracked
          </p>
        ) : (
          <SettingsProblem
            title={couldNotLoad("the import")}
            detail={grafanaProblemText(query.error)}
            retrying={query.isFetching}
            onRetry={() => void query.refetch()}
          />
        )}
      </SettingsCard>
    )
  }
  const sync = query.data
  if (sync === undefined) {
    return (
      <SettingsCard title={title}>
        <div className="p-4" aria-busy="true">
          <Skeleton className="h-4 w-48" />
        </div>
      </SettingsCard>
    )
  }
  return (
    <SettingsCard title={title}>
      <Progress connectionId={connectionId} syncId={syncId} sync={sync} />
      <Results results={sync.results} />
    </SettingsCard>
  )
}

function Progress({
  connectionId,
  syncId,
  sync,
}: Props & { sync: GrafanaImport }) {
  const status = statuses[sync.status]
  const neverListed = sync.status === "failed" && sync.total === 0
  const cancel = useCancelImport(connectionId, syncId)
  return (
    <div
      role="status"
      className="flex flex-wrap items-center gap-x-4 gap-y-1 border-b px-4 py-3 text-13"
    >
      <StatusLabel tone={status.tone}>{status.label}</StatusLabel>
      {neverListed ? null : (
        <>
          <span>
            {sync.total === 0 && sync.status === "running"
              ? "Listing dashboards"
              : `${sync.done} of ${sync.total} dashboards`}
          </span>
          <span className="text-muted-foreground">
            {sync.failed} failed, {sync.skipped} skipped
          </span>
        </>
      )}
      {sync.error === null ? null : (
        <span className="text-destructive">{sync.error}</span>
      )}
      {sync.allowed_actions.includes("cancel") ? (
        <Button
          variant="outline"
          size="sm"
          className="ml-auto"
          disabled={cancel.isPending}
          focusableWhenDisabled
          aria-busy={cancel.isPending}
          onClick={() =>
            cancel.mutate(undefined, {
              onError: (error) => toast.error(grafanaProblemText(error)),
            })
          }
        >
          {cancel.isPending ? (
            <LoaderCircleIcon
              aria-hidden="true"
              className="motion-safe:animate-spin"
            />
          ) : null}
          Stop import
        </Button>
      ) : null}
    </div>
  )
}

function Group({
  label,
  results,
  open,
  children,
}: {
  label: string
  results: GrafanaImportResult[]
  open: boolean
  children: (result: GrafanaImportResult) => ReactNode
}) {
  if (results.length === 0) return null
  const summary = (
    <>
      {label}
      <Count value={results.length} />
    </>
  )
  const list = (
    <ul className="flex flex-col gap-1.5 pt-1.5">
      {results.map((result) => (
        <li key={result.uid} className="text-13">
          {children(result)}
        </li>
      ))}
    </ul>
  )
  return (
    <div className="border-b px-4 py-3 last:border-b-0">
      {open ? (
        <>
          <h3 className="flex items-center text-13 font-medium">{summary}</h3>
          {list}
        </>
      ) : (
        <details className="group/disclosure">
          <summary className="flex cursor-pointer list-none items-center gap-1.5 rounded-control text-13 font-medium outline-none focus-visible:ring-2 focus-visible:ring-ring [&::-webkit-details-marker]:hidden">
            <ChevronRightIcon
              aria-hidden="true"
              className="size-3.5 flex-none text-muted-foreground group-open/disclosure:rotate-90 motion-safe:transition-transform"
            />
            <span>{summary}</span>
          </summary>
          {list}
        </details>
      )}
    </div>
  )
}

function Uid({ uid }: { uid: string }) {
  return <span className="font-mono text-xs text-muted-foreground">{uid}</span>
}

function DashboardTitle({ result }: { result: GrafanaImportResult }) {
  if (result.dashboard_id === null) return <>{result.title}</>
  return (
    <Link
      {...dashboardLink(result.dashboard_id, result.title)}
      className="underline-offset-2 hover:underline"
    >
      {result.title}
    </Link>
  )
}

function Results({ results }: { results: GrafanaImportResult[] }) {
  const groups = groupResults(results)
  return (
    <>
      <Group label="Failed" results={groups.failed} open>
        {(result) => (
          <div className="flex flex-wrap items-baseline gap-x-2">
            <span className="wrap-anywhere">{result.title}</span>
            <Uid uid={result.uid} />
            <span className="text-destructive">{result.error}</span>
          </div>
        )}
      </Group>
      <Group label="Need repair" results={groups.needsRepair} open>
        {(result) => (
          <div className="flex flex-wrap items-baseline gap-x-2">
            <DashboardTitle result={result} />
            <span className="text-muted-foreground">
              {result.unverified_panels} unverified, {result.placeholder_panels}{" "}
              placeholders
            </span>
          </div>
        )}
      </Group>
      {groups.needsRepair.length === 0 ? null : (
        <div className="border-b px-4 py-3 text-13">
          <Link
            to="/dashboards"
            search={{ kind: importedFilter }}
            className="text-13 font-medium underline underline-offset-2 hover:text-muted-foreground"
          >
            Open the repair queue
          </Link>
        </div>
      )}
      <Group label="Imported" results={groups.imported} open={false}>
        {(result) => <DashboardTitle result={result} />}
      </Group>
      <Group label="Skipped" results={groups.skipped} open={false}>
        {(result) => (
          <div className="flex flex-wrap items-baseline gap-x-2">
            <DashboardTitle result={result} />
            <Uid uid={result.uid} />
          </div>
        )}
      </Group>
    </>
  )
}
