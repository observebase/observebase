import { useId, useMemo, useState, type ReactElement } from "react"
import { useQuery } from "@tanstack/react-query"
import { Link } from "@tanstack/react-router"
import { LoaderCircleIcon } from "lucide-react"
import { toast } from "sonner"

import { loadProblemText } from "@/api/errors"
import { DataGrid, type DataGridColumn } from "@/components/data-grid/data-grid"
import { TruncatedText } from "@/components/data-grid/truncated-text"
import { LoadProblem } from "@/components/load-problem"
import { Pager } from "@/components/pager"
import { RelativeTime } from "@/components/relative-time"
import { StatusLabel } from "@/components/status-label"
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog"
import { Button } from "@/components/ui/button"
import {
  hoverableWhenDisabled,
  useDisabledReason,
} from "@/components/ui/disabled-reason"
import { Skeleton } from "@/components/ui/skeleton"
import { pageSearch, type ListSearch } from "@/dashboards/list-filters"
import { couldNotLoad, noModelText } from "@/lib/copy"
import { dashboardLink } from "@/lib/links"
import { offsetPageState, pagingOf, searchPageSize } from "@/lib/paging"
import { useAgentInfo } from "@/observebase/queries"

import { repairsQuery, useRequestRepairs, type RepairsQueued } from "./queries"
import {
  outcomeLines,
  placeholdersText,
  repairAllReason,
  repairState,
  unverifiedText,
  type RepairItem,
} from "./repair-state"

const noItems: RepairItem[] = []

function announce(outcome: RepairsQueued) {
  const [first, ...rest] = outcomeLines(outcome)
  toast.success(
    first,
    rest.length === 0 ? undefined : { description: rest.join(" ") }
  )
}

type RepairTarget = Parameters<
  ReturnType<typeof useRequestRepairs>["mutate"]
>[0]

function requestedId(target: RepairTarget): string | null {
  return "dashboardId" in target ? target.dashboardId : null
}

export function RepairQueue({
  folderId,
  search,
}: {
  folderId: string | null
  search: ListSearch
}) {
  const { page, pageSize } = pagingOf(search)
  const agent = useAgentInfo()
  const agentAvailable = agent.data?.available ?? false
  const list = useQuery(repairsQuery(folderId, page, pageSize))
  const request = useRequestRepairs()
  const items = list.data?.dashboards ?? noItems
  const pendingId = request.isPending ? requestedId(request.variables) : null

  function requestRepairs(target: RepairTarget) {
    request.mutate(target, {
      onSuccess: announce,
      onError: (error) => toast.error(loadProblemText(error)),
    })
  }

  return (
    <>
      <div className="mb-3 flex flex-wrap items-center gap-x-4 gap-y-2">
        {agent.data !== undefined && !agentAvailable ? (
          <p className="text-13 text-muted-foreground">
            <StatusLabel tone="warning">{noModelText}.</StatusLabel>
          </p>
        ) : null}
        <div className="ml-auto">
          <RepairAll
            reason={
              list.data === undefined
                ? null
                : repairAllReason(items, list.data.total_count, agentAvailable)
            }
            pending={request.isPending && pendingId === null}
            onConfirm={() => requestRepairs({ all: true, folderId })}
          />
        </div>
      </div>
      {list.isError && list.data === undefined ? (
        <LoadProblem
          title={couldNotLoad("the repair queue")}
          detail={loadProblemText(list.error)}
          retrying={list.isFetching}
          onRetry={() => void list.refetch()}
        />
      ) : list.data === undefined ? (
        <Skeleton className="h-32 w-full" />
      ) : items.length === 0 && page === 1 ? (
        <p className="rounded-card border bg-background px-4 py-6 text-13 text-muted-foreground">
          No imported dashboard has failing panels or placeholders.
        </p>
      ) : (
        <RepairTable
          items={items}
          agentAvailable={agentAvailable}
          pendingId={pendingId}
          onRepair={(dashboardId) => requestRepairs({ dashboardId })}
          pager={
            <Pager
              state={offsetPageState({
                page,
                pageSize,
                total: list.data.total_count,
              })}
              noun="dashboards"
              qualifier=""
              busy={list.isFetching}
              navigation={{
                kind: "links",
                search: (target, size) =>
                  pageSearch(
                    { ...search, page_size: searchPageSize(size) },
                    target
                  ),
              }}
            />
          }
        />
      )}
    </>
  )
}

function RepairAll({
  reason,
  pending,
  onConfirm,
}: {
  reason: string | null
  pending: boolean
  onConfirm: () => void
}) {
  const [open, setOpen] = useState(false)
  const blocked = useDisabledReason(reason)
  return (
    <>
      <Button
        variant="outline"
        className={hoverableWhenDisabled}
        disabled={reason !== null || pending}
        focusableWhenDisabled
        aria-busy={pending}
        {...blocked.props}
        onClick={() => setOpen(true)}
      >
        {pending ? (
          <LoaderCircleIcon
            aria-hidden="true"
            className="motion-safe:animate-spin"
          />
        ) : null}
        Repair all
      </Button>
      <span className="sr-only">{blocked.hint}</span>
      <AlertDialog open={open} onOpenChange={setOpen}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>
              Queue a repair for every dashboard in this list?
            </AlertDialogTitle>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>Cancel</AlertDialogCancel>
            <AlertDialogAction
              onClick={() => {
                setOpen(false)
                onConfirm()
              }}
            >
              Repair all
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </>
  )
}

function RepairAction({
  item,
  agentAvailable,
  pending,
  onRepair,
}: {
  item: RepairItem
  agentAvailable: boolean
  pending: boolean
  onRepair: () => void
}) {
  const reasonId = useId()
  const state = repairState(item, agentAvailable)
  return (
    <>
      <Button
        variant="outline"
        size="sm"
        disabled={!state.canRepair || pending}
        focusableWhenDisabled
        aria-busy={pending}
        aria-describedby={state.reason === null ? undefined : reasonId}
        title={state.reason ?? undefined}
        onClick={onRepair}
      >
        {pending ? (
          <LoaderCircleIcon
            aria-hidden="true"
            className="motion-safe:animate-spin"
          />
        ) : null}
        Repair with the agent
      </Button>
      {state.reason === null ? null : (
        <span id={reasonId} className="sr-only">
          {state.reason}
        </span>
      )}
    </>
  )
}

function repairColumns({
  agentAvailable,
  pendingId,
  onRepair,
}: {
  agentAvailable: boolean
  pendingId: string | null
  onRepair: (dashboardId: string) => void
}): DataGridColumn<RepairItem>[] {
  return [
    {
      id: "dashboard",
      header: "Dashboard",
      minWidth: 200,
      flex: 2,
      autoHeight: true,
      cell: (item) => (
        <Link
          {...dashboardLink(item.id, item.title)}
          className="font-medium wrap-anywhere underline-offset-2 hover:underline"
        >
          <TruncatedText lines={2} className="wrap-anywhere">
            {item.title}
          </TruncatedText>
        </Link>
      ),
    },
    {
      id: "folder",
      header: "Folder",
      minWidth: 160,
      flex: 2,
      autoHeight: true,
      cell: (item) => (
        <TruncatedText lines={2} className="wrap-anywhere">
          {item.folder.title}
        </TruncatedText>
      ),
    },
    {
      id: "unverified",
      header: "Unverified",
      width: 190,
      cell: (item) => unverifiedText(item),
    },
    {
      id: "placeholders",
      header: "Placeholders",
      width: 130,
      cell: (item) => placeholdersText(item),
    },
    {
      id: "imported",
      header: "Imported",
      width: 120,
      cell: (item) => (
        <span className="whitespace-nowrap">
          <RelativeTime iso={item.last_import_at} fallback="Not imported" />
        </span>
      ),
    },
    {
      id: "repair",
      header: "Repair",
      minWidth: 140,
      flex: 1,
      autoHeight: true,
      cell: (item) => {
        const state = repairState(item, agentAvailable)
        return state.tone === null || state.label === null ? (
          <span className="text-muted-foreground">Not requested</span>
        ) : (
          <div className="flex flex-col gap-0.5 py-1.5">
            <StatusLabel tone={state.tone}>{state.label}</StatusLabel>
            {item.repair?.finished_at ? (
              <span className="text-xs text-muted-foreground">
                <RelativeTime iso={item.repair.finished_at} />
              </span>
            ) : null}
          </div>
        )
      },
    },
    {
      id: "actions",
      header: "Actions",
      headerCell: () => <span className="sr-only">Actions</span>,
      width: 190,
      action: true,
      cell: (item) => (
        <RepairAction
          item={item}
          agentAvailable={agentAvailable}
          pending={pendingId === item.id}
          onRepair={() => onRepair(item.id)}
        />
      ),
    },
  ]
}

const repairItemId = (item: RepairItem) => item.id

function RepairTable({
  items,
  agentAvailable,
  pendingId,
  onRepair,
  pager,
}: {
  items: RepairItem[]
  agentAvailable: boolean
  pendingId: string | null
  onRepair: (dashboardId: string) => void
  pager: ReactElement
}) {
  const columns = useMemo(
    () => repairColumns({ agentAvailable, pendingId, onRepair }),
    [agentAvailable, pendingId, onRepair]
  )
  return (
    <DataGrid
      label="Dashboards to repair"
      rows={items}
      columns={columns}
      rowId={repairItemId}
      pager={pager}
    />
  )
}
