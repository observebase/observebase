import { useId } from "react"
import { useQuery } from "@tanstack/react-query"
import { Link } from "@tanstack/react-router"

import { loadProblemText } from "@/api/errors"
import { DataGrid, type DataGridColumn } from "@/components/data-grid/data-grid"
import { LoadProblem } from "@/components/load-problem"
import { RelativeTime } from "@/components/relative-time"
import { StatusLabel } from "@/components/status-label"
import { Pager } from "@/components/pager"
import { useButtonPaging } from "@/components/use-button-paging"
import { couldNotLoad } from "@/lib/copy"
import { offsetPageState } from "@/lib/paging"
import { observationLink } from "@/lib/links"
import {
  folderObservationsQuery,
  type Observation,
} from "@/observations/queries"
import { plainTitle } from "@/comments/plain-title"

const columns: DataGridColumn<Observation>[] = [
  {
    id: "title",
    header: "Title",
    minWidth: 240,
    flex: 2,
    autoHeight: true,
    cell: (observation) => (
      <Link
        {...observationLink(observation.id)}
        className="rounded-sm font-medium wrap-anywhere underline-offset-3 outline-none hover:underline focus-visible:ring-2 focus-visible:ring-ring"
      >
        {plainTitle(observation.title)}
      </Link>
    ),
  },
  {
    id: "state",
    header: "State",
    width: 110,
    cell: (observation) =>
      observation.state === "open" ? (
        <StatusLabel tone="ok">Open</StatusLabel>
      ) : (
        <StatusLabel tone="none">Resolved</StatusLabel>
      ),
  },
  {
    id: "updated",
    header: "Updated",
    width: 130,
    cell: (observation) => (
      <span className="text-muted-foreground">
        <RelativeTime iso={observation.updated_at} />
      </span>
    ),
  },
]

const observationId = (observation: Observation) => observation.id

export function FolderObservations({
  folderId,
  labelledBy,
}: {
  folderId: string
  labelledBy?: string
}) {
  const ownHeadingId = useId()
  const headingId = labelledBy ?? ownHeadingId
  const { page, pageSize, navigation } = useButtonPaging()
  const list = useQuery(folderObservationsQuery(folderId, page, pageSize))

  if (list.isError && list.data === undefined) {
    return (
      <LoadProblem
        title={couldNotLoad("this folder's observations")}
        detail={loadProblemText(list.error)}
        retrying={list.isFetching}
        onRetry={() => void list.refetch()}
      />
    )
  }
  if (list.data === undefined) return null
  const observations = list.data.observations

  return (
    <div className={labelledBy === undefined ? "mt-6" : undefined}>
      {labelledBy === undefined ? (
        <h2 id={headingId} className="mb-2 text-sm font-semibold">
          Observations
        </h2>
      ) : null}
      {observations.length === 0 && page === 1 ? (
        <p className="text-13 text-muted-foreground">
          No observations in this folder
        </p>
      ) : (
        <DataGrid
          labelledBy={headingId}
          rows={observations}
          columns={columns}
          rowId={observationId}
          pager={
            <Pager
              state={offsetPageState({
                page,
                pageSize,
                total: list.data.total_count,
              })}
              noun="observations"
              qualifier=""
              busy={list.isFetching}
              navigation={navigation}
            />
          }
        />
      )}
    </div>
  )
}
