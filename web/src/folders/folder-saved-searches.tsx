import { useId } from "react"
import { useQuery } from "@tanstack/react-query"
import { Link } from "@tanstack/react-router"

import { loadProblemText } from "@/api/errors"
import { DataGrid, type DataGridColumn } from "@/components/data-grid/data-grid"
import { LoadProblem } from "@/components/load-problem"
import { Pager } from "@/components/pager"
import { RelativeTime } from "@/components/relative-time"
import { useButtonPaging } from "@/components/use-button-paging"
import { couldNotLoad } from "@/lib/copy"
import { offsetPageState } from "@/lib/paging"
import { savedSearchLocation } from "@/saved-searches/links"
import {
  savedSearchesPageQuery,
  type SavedSearch,
} from "@/saved-searches/queries"
import { SavedSearchRowMenu } from "@/saved-searches/saved-search-row-menu"

const kindLabels = {
  logs: "Logs",
  traces: "Traces",
  metrics: "Metrics",
} as const

const columns: DataGridColumn<SavedSearch>[] = [
  {
    id: "title",
    header: "Title",
    minWidth: 200,
    flex: 2,
    autoHeight: true,
    cell: (saved) => (
      <Link
        {...savedSearchLocation(saved)}
        className="rounded-sm font-medium wrap-anywhere underline-offset-3 outline-none hover:underline focus-visible:ring-2 focus-visible:ring-ring"
      >
        {saved.title}
      </Link>
    ),
  },
  {
    id: "kind",
    header: "Kind",
    width: 110,
    cell: (saved) => (
      <span className="text-muted-foreground">{kindLabels[saved.kind]}</span>
    ),
  },
  {
    id: "datasource",
    header: "Datasource",
    minWidth: 140,
    flex: 1,
    cell: (saved) => (
      <span className="truncate font-mono text-xs text-muted-foreground">
        {saved.datasource_uid}
      </span>
    ),
  },
  {
    id: "updated",
    header: "Updated",
    width: 110,
    cell: (saved) => (
      <span className="text-muted-foreground">
        <RelativeTime iso={saved.updated_at} />
      </span>
    ),
  },
  {
    id: "actions",
    header: "Actions",
    headerCell: () => <span className="sr-only">Actions</span>,
    width: 56,
    action: true,
    cell: (saved) => <SavedSearchRowMenu saved={saved} />,
  },
]

const savedSearchId = (saved: SavedSearch) => saved.id

export function FolderSavedSearches({ folderId }: { folderId: string }) {
  const headingId = useId()
  const { page, pageSize, navigation } = useButtonPaging()
  const query = useQuery(savedSearchesPageQuery({ folderId }, page, pageSize))

  if (query.isError) {
    return (
      <LoadProblem
        title={couldNotLoad("this folder's saved searches")}
        detail={loadProblemText(query.error)}
        retrying={query.isFetching}
        onRetry={() => void query.refetch()}
      />
    )
  }
  const searches = query.data?.saved_searches ?? []
  const total = query.data?.total_count ?? 0
  if (total === 0) return null

  return (
    <div className="mt-6">
      <h2 id={headingId} className="mb-2 text-sm font-semibold">
        Saved searches
      </h2>
      <DataGrid
        labelledBy={headingId}
        rows={searches}
        columns={columns}
        rowId={savedSearchId}
        pager={
          <Pager
            state={offsetPageState({ page, pageSize, total })}
            noun="saved searches"
            qualifier=""
            busy={query.isFetching}
            navigation={navigation}
          />
        }
      />
    </div>
  )
}
