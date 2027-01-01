import { useQuery } from "@tanstack/react-query"
import { Link } from "@tanstack/react-router"
import { LoaderCircleIcon, PlusIcon } from "lucide-react"
import { useRef, useState, type ReactElement } from "react"
import { toast } from "sonner"

import { loadProblemText } from "@/api/errors"
import { EmptyState } from "@/components/empty-state"
import { LoadProblem } from "@/components/load-problem"
import { RelativeTime } from "@/components/relative-time"
import { StatusLabel } from "@/components/status-label"
import { DataGrid, type DataGridColumn } from "@/components/data-grid/data-grid"
import { TruncatedText } from "@/components/data-grid/truncated-text"
import { Button, buttonVariants } from "@/components/ui/button"
import { Pager } from "@/components/pager"
import { Skeleton } from "@/components/ui/skeleton"
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from "@/components/ui/tooltip"
import { couldNotLoad } from "@/lib/copy"
import {
  defaultPageSize,
  offsetPageState,
  searchPageSize,
  type PageSize,
} from "@/lib/paging"
import { listsNoAddedDatasource } from "@/home/no-datasources"
import { logsLink, metricsLink, tracesLink } from "@/lib/links"
import { cn } from "@/lib/utils"

import { AudienceBadge } from "./audience-badge"
import { DatasourceLogo } from "./datasource-logo"
import { RemoveDatasourceDialog } from "./remove-datasource"
import { SourceRowMenu } from "./source-row-menu"

import {
  exploreTargets,
  rowLabel,
  sourceLabel,
  statusExplanation,
  statusOf,
  typeLabel,
  usageLabel,
} from "./format"
import type { DatasourcesSearch } from "./datasources-search"
import {
  datasourcePageQuery,
  datasourcesQuery,
  useDatasourcesLive,
  useRecheckDatasource,
  type DatasourceStatus,
} from "./queries"

function datasourceId(datasource: DatasourceStatus): string {
  return datasource.uid
}

const fileReason =
  "This one comes from the datasources file. Change the file and restart the server."
const actionsWidth = 325
const typeShownFrom = 860
const usedByShownFrom = 970
const checkedShownFrom = 1070

type Props = {
  search: DatasourcesSearch
  onAdd: (trigger: HTMLElement) => void
  onEdit: (uid: string, trigger: HTMLElement) => void
}

export function DatasourceTable({ search, onAdd, onEdit }: Props) {
  const page = search.page ?? 1
  const pageSize = search.page_size ?? defaultPageSize
  const datasources = useQuery(datasourcePageQuery(page, pageSize))
  useDatasourcesLive()
  const everyDatasource = useQuery(datasourcesQuery())
  const recheck = useRecheckDatasource()

  const listed = everyDatasource.data ?? datasources.data?.datasources ?? []

  function runRecheck(datasource: DatasourceStatus) {
    const label = rowLabel(datasource, listed)
    recheck.mutate(datasource.uid, {
      onSuccess: (status) => {
        const { text } = statusOf(status)
        if (status.healthy) toast.success(`${label}: ${text}`)
        else toast.error(`${label}: ${text}`)
      },
      onError: (error) =>
        toast.error(`Could not recheck ${label}: ${error.message}`),
    })
  }

  if (datasources.status === "pending") {
    return (
      <div className="flex flex-col gap-3" aria-busy="true">
        {[0, 1, 2].map((index) => (
          <Skeleton key={index} className="h-5 w-full" />
        ))}
      </div>
    )
  }

  if (datasources.data === undefined) {
    return (
      <LoadProblem
        title={couldNotLoad("datasources")}
        detail={loadProblemText(datasources.error)}
        retrying={datasources.isFetching}
        onRetry={() => void datasources.refetch()}
      />
    )
  }

  const rows = datasources.data.datasources
  const total = datasources.data.total_count
  const noneAdded =
    total === rows.length && listsNoAddedDatasource(rows) ? (
      <EmptyState
        framed
        title="No datasources added yet"
        docs="connect/datasources-in-the-app"
        action={
          <Button
            variant="outline"
            size="sm"
            onClick={(event) => onAdd(event.currentTarget)}
          >
            <PlusIcon aria-hidden="true" />
            Add a datasource
          </Button>
        }
      >
        Add one so that dashboards, explorers and agents have data to read.
      </EmptyState>
    ) : null

  if (total === 0) return noneAdded

  const grid = (
    <DatasourceGrid
      datasources={rows}
      listed={listed}
      pager={
        <DatasourcePager
          page={page}
          pageSize={pageSize}
          total={total}
          busy={datasources.isFetching}
        />
      }
      recheck={recheck}
      onRecheck={runRecheck}
      onEdit={onEdit}
    />
  )
  return noneAdded === null ? (
    grid
  ) : (
    <div className="flex flex-col gap-6">
      {noneAdded}
      {grid}
    </div>
  )
}

function DatasourceGrid({
  datasources,
  listed,
  pager,
  recheck,
  onRecheck,
  onEdit,
}: {
  datasources: readonly DatasourceStatus[]
  listed: readonly DatasourceStatus[]
  pager: ReactElement
  recheck: ReturnType<typeof useRecheckDatasource>
  onRecheck: (datasource: DatasourceStatus) => void
  onEdit: Props["onEdit"]
}) {
  const columns: DataGridColumn<DatasourceStatus>[] = [
    {
      id: "name",
      header: "Name",
      minWidth: 160,
      flex: 1,
      autoHeight: true,
      cell: (datasource) => (
        <div className="min-w-0 py-2">
          <DatasourceName datasource={datasource} />
        </div>
      ),
    },
    {
      id: "type",
      header: "Type",
      minWidth: 160,
      hideBelow: typeShownFrom,
      autoHeight: true,
      cell: (datasource) => (
        <div className="flex flex-col py-2">
          <span>{typeLabel(datasource.type)}</span>
          <span className="text-xs text-muted-foreground">
            {sourceLabel(datasource.source)}
          </span>
        </div>
      ),
    },
    {
      id: "status",
      header: "Status",
      status: true,
      minWidth: 160,
      flex: 4,
      autoHeight: true,
      cell: (datasource) => {
        const { tone, text, advice } = statusOf(datasource)
        const explanation = statusExplanation(datasource.detail, advice)
        return (
          <div className="flex min-w-0 flex-col gap-0.5 py-2">
            <div className="flex min-w-0">
              <StatusLabel tone={tone}>
                <TruncatedText>{text}</TruncatedText>
              </StatusLabel>
            </div>
            {explanation === "" ? null : (
              <StatusExplanation text={explanation} />
            )}
          </div>
        )
      },
    },
    {
      id: "usedBy",
      header: "Used by",
      minWidth: 120,
      hideBelow: usedByShownFrom,
      cell: (datasource) => (
        <span className="text-muted-foreground">
          {usageLabel(datasource.dashboard_count)}
        </span>
      ),
    },
    {
      id: "checked",
      header: "Checked",
      align: "right",
      minWidth: 100,
      hideBelow: checkedShownFrom,
      cell: (datasource) => (
        <span className="text-muted-foreground">
          <RelativeTime iso={datasource.checked_at} />
        </span>
      ),
    },
    {
      id: "actions",
      header: "Actions",
      action: true,
      align: "right",
      width: actionsWidth,
      autoHeight: true,
      cell: (datasource) => (
        <div className="flex flex-wrap justify-end gap-1.5 py-1.5">
          <RecheckButton
            label={rowLabel(datasource, listed)}
            pending={recheck.isPending && recheck.variables === datasource.uid}
            onRecheck={() => onRecheck(datasource)}
          />
          <ExploreLinks
            datasource={datasource}
            label={rowLabel(datasource, listed)}
          />
          {datasource.source === "builtin" ? null : (
            <DatasourceMenu
              datasource={datasource}
              label={rowLabel(datasource, listed)}
              onEdit={(trigger) => onEdit(datasource.uid, trigger)}
            />
          )}
        </div>
      ),
    },
  ]

  return (
    <DataGrid
      label="Datasources"
      rows={datasources}
      columns={columns}
      rowId={datasourceId}
      rowAttributes={(datasource) => ({ "data-uid": datasource.uid })}
      pager={pager}
    />
  )
}

function DatasourceMenu({
  datasource,
  label,
  onEdit,
}: {
  datasource: DatasourceStatus
  label: string
  onEdit: (trigger: HTMLElement) => void
}) {
  const [removing, setRemoving] = useState(false)
  const trigger = useRef<HTMLElement | null>(null)
  return (
    <>
      <SourceRowMenu
        label={label}
        lockedReason={datasource.source === "file" ? fileReason : null}
        onEdit={onEdit}
        onRemove={(from) => {
          trigger.current = from
          setRemoving(true)
        }}
      />
      <RemoveDatasourceDialog
        datasource={datasource}
        label={label}
        open={removing}
        onOpenChange={setRemoving}
        returnFocus={trigger}
      />
    </>
  )
}

function StatusExplanation({ text }: { text: string }) {
  return (
    <Tooltip>
      <TooltipTrigger
        render={
          <span
            tabIndex={0}
            className="line-clamp-2 rounded-control pl-[19px] text-xs wrap-anywhere text-muted-foreground outline-none focus-visible:ring-2 focus-visible:ring-ring narrow:line-clamp-none"
          />
        }
      >
        {text}
      </TooltipTrigger>
      <TooltipContent>{text}</TooltipContent>
    </Tooltip>
  )
}

function DatasourcePager({
  page,
  pageSize,
  total,
  busy,
}: {
  page: number
  pageSize: PageSize
  total: number
  busy: boolean
}) {
  return (
    <Pager
      state={offsetPageState({ page, pageSize, total })}
      noun="datasources"
      qualifier=""
      busy={busy}
      navigation={{
        kind: "links",
        search: (nextPage, nextSize) => ({
          ...(nextPage > 1 ? { page: nextPage } : {}),
          ...(searchPageSize(nextSize) === undefined
            ? {}
            : { page_size: nextSize }),
        }),
      }}
    />
  )
}

function DatasourceName({ datasource }: { datasource: DatasourceStatus }) {
  if (datasource.name === datasource.uid) {
    return (
      <div className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1">
        <span className="flex min-w-0 items-center gap-2">
          <DatasourceLogo type={datasource.type} />
          <span className="min-w-0 font-mono text-xs font-medium wrap-anywhere">
            {datasource.uid}
          </span>
        </span>
        <AudienceBadge datasource={datasource} />
      </div>
    )
  }
  return (
    <div className="flex min-w-0 flex-col">
      <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
        <span className="flex min-w-0 items-center gap-2">
          <DatasourceLogo type={datasource.type} />
          <span className="min-w-0 font-medium wrap-break-word">
            {datasource.name}
          </span>
        </span>
        <AudienceBadge datasource={datasource} />
      </div>
      <span className="font-mono text-xs font-normal wrap-anywhere text-muted-foreground">
        {datasource.uid}
      </span>
    </div>
  )
}

function RecheckButton({
  label,
  pending,
  onRecheck,
}: {
  label: string
  pending: boolean
  onRecheck: () => void
}) {
  return (
    <Button
      variant="outline"
      size="xs"
      disabled={pending}
      aria-busy={pending}
      aria-label={`Recheck ${label}`}
      onClick={onRecheck}
    >
      {pending ? (
        <LoaderCircleIcon
          aria-hidden="true"
          className="motion-safe:animate-spin"
        />
      ) : null}
      Recheck
    </Button>
  )
}

const exploreLinkClass = cn(buttonVariants({ variant: "outline", size: "xs" }))

function ExploreLinks({
  datasource,
  label,
}: {
  datasource: DatasourceStatus
  label: string
}) {
  const targets = exploreTargets(datasource.type)
  if (targets.length === 0) return null
  return (
    <>
      {targets.includes("logs") ? (
        <Link
          {...logsLink(datasource.uid)}
          aria-label={`Explore logs in ${label}`}
          className={exploreLinkClass}
        >
          Explore logs
        </Link>
      ) : null}
      {targets.includes("traces") ? (
        <Link
          {...tracesLink(datasource.uid)}
          aria-label={`Search traces in ${label}`}
          className={exploreLinkClass}
        >
          Search traces
        </Link>
      ) : null}
      {targets.includes("metrics") ? (
        <Link
          {...metricsLink(datasource.uid)}
          aria-label={`Explore metrics in ${label}`}
          className={exploreLinkClass}
        >
          Explore metrics
        </Link>
      ) : null}
    </>
  )
}
