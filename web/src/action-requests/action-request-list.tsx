import { useInfiniteQuery } from "@tanstack/react-query"
import { Link } from "@tanstack/react-router"

import { loadProblemText } from "@/api/errors"
import type { ActionRequestFilter } from "@/api/keys"
import { AuthorMark } from "@/components/author-mark"
import { DataGrid, type DataGridColumn } from "@/components/data-grid/data-grid"
import { EmptyState } from "@/components/empty-state"
import { LoadProblem } from "@/components/load-problem"
import { RelativeTime } from "@/components/relative-time"
import { StatusLabel } from "@/components/status-label"
import { Button } from "@/components/ui/button"
import { Skeleton } from "@/components/ui/skeleton"
import { Tabs, TabsList, TabsTrigger } from "@/components/ui/tabs"
import { actorText, markOf } from "@/lib/author"
import { couldNotLoad } from "@/lib/copy"
import { actionRequestLink } from "@/lib/links"

import { stateViews } from "./action-request-text"
import {
  actionRequestsQuery,
  useActionRequestsLive,
  type ActionRequest,
} from "./queries"

const columns: DataGridColumn<ActionRequest>[] = [
  {
    id: "tool",
    header: "Tool",
    minWidth: 200,
    flex: 2,
    cell: (request) => (
      <Link
        {...actionRequestLink(request.id)}
        className="truncate font-medium underline-offset-4 hover:underline"
      >
        {request.tool}
      </Link>
    ),
  },
  {
    id: "source",
    header: "Source",
    minWidth: 140,
    flex: 1,
    cell: (request) => <span className="truncate">{request.source.name}</span>,
  },
  {
    id: "requested-by",
    header: "Requested by",
    minWidth: 180,
    flex: 1,
    cell: (request) => (
      <span className="inline-flex min-w-0 items-center gap-1.5">
        <AuthorMark mark={markOf(request.requested_by)} size={20} />
        <span className="truncate">{actorText(request.requested_by)}</span>
      </span>
    ),
  },
  {
    id: "state",
    header: "State",
    width: 180,
    status: true,
    cell: (request) => {
      const view = stateViews[request.state]
      return <StatusLabel tone={view.tone}>{view.label}</StatusLabel>
    },
  },
  {
    id: "created-at",
    header: "Requested",
    width: 120,
    cell: (request) => <RelativeTime iso={request.created_at} />,
  },
]

export function ActionRequestList({
  filter,
  onFilter,
}: {
  filter: ActionRequestFilter
  onFilter: (next: ActionRequestFilter) => void
}) {
  const query = useInfiniteQuery(actionRequestsQuery(filter))
  useActionRequestsLive()
  const requests = query.data?.pages.flatMap((page) => page.action_requests)
  return (
    <div className="flex flex-col gap-3">
      <Tabs
        value={filter}
        onValueChange={(next) => onFilter(next === "all" ? "all" : "waiting")}
      >
        <TabsList aria-label="Action requests shown">
          <TabsTrigger value="waiting">Waiting</TabsTrigger>
          <TabsTrigger value="all">All</TabsTrigger>
        </TabsList>
      </Tabs>
      {requests === undefined ? (
        query.isError ? (
          <LoadProblem
            title={couldNotLoad("the action requests")}
            detail={loadProblemText(query.error)}
            retrying={query.isFetching}
            onRetry={() => void query.refetch()}
          />
        ) : (
          <Skeleton aria-busy="true" className="h-28 rounded-card" />
        )
      ) : requests.length === 0 ? (
        <EmptyState
          framed
          title={
            filter === "waiting" ? "Nothing waits for approval" : "No requests"
          }
        >
          When an agent asks to run a tool that may change something, the exact
          call waits here until a user approves or rejects it.
        </EmptyState>
      ) : (
        <>
          <DataGrid
            label="Action requests"
            rows={requests}
            columns={columns}
            rowId={(request) => request.id}
          />
          {query.hasNextPage ? (
            <div className="flex">
              <Button
                variant="outline"
                disabled={query.isFetchingNextPage}
                aria-busy={query.isFetchingNextPage}
                onClick={() => void query.fetchNextPage()}
              >
                Load more
              </Button>
            </div>
          ) : null}
        </>
      )}
    </div>
  )
}
