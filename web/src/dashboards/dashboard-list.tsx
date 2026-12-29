import { useRouteContext } from "@tanstack/react-router"
import { useCallback, useMemo, useState, type RefObject } from "react"

import { loadProblemText } from "@/api/errors"
import { DataGrid } from "@/components/data-grid/data-grid"
import { LoadProblem } from "@/components/load-problem"
import { Pager } from "@/components/pager"
import { moveChoices } from "@/folders/move-targets"
import { importedFilter } from "@/health/health-labels"
import { ListHealthProvider } from "@/health/list-health"
import { RepairQueue } from "@/import/repair/repair-page"
import { couldNotLoad } from "@/lib/copy"
import { offsetPageState, searchPageSize } from "@/lib/paging"
import { roleAtLeast } from "@/lib/roles"

import { BulkMoveBar } from "./bulk-move-bar"
import {
  actionsColumn,
  dashboardColumns,
  folderColumn,
  folderColumnWidth,
  type DashboardRow,
} from "./dashboard-columns"
import { listSummary } from "./folder-groups"
import { EmptyList, emptyListOf } from "./list-empty-state"
import { FilterRow } from "./list-filter-row"
import {
  inFolder,
  pageSearch,
  withoutPage,
  type ListSearch,
} from "./list-filters"
import { useListRows } from "./list-rows"
import { ListSelectionProvider } from "./list-selection"
import { useDashboardListLive } from "./live/use-dashboards-live"
import { useBulkSelection } from "./use-bulk-selection"
import {
  useListedDashboards,
  type ListedDashboards,
} from "./use-listed-dashboards"
import { usePageFocus } from "./use-page-focus"

const groupedColumns = [...dashboardColumns, actionsColumn]
const [titleColumn, ...restColumns] = dashboardColumns
if (titleColumn === undefined) throw new Error("no dashboard columns")
const flatColumns = [
  titleColumn,
  folderColumn,
  ...restColumns.map((column) =>
    column.hideBelow === undefined
      ? column
      : { ...column, hideBelow: column.hideBelow + folderColumnWidth }
  ),
  actionsColumn,
]
const dashboardRowId = (row: DashboardRow) => row.id

function summaryOf(
  { query, ready, flat, total, pageSize, sections }: ListedDashboards,
  folderLocked: boolean
): string | undefined {
  if (query.isPaused) {
    return "Offline. The list loads when you are back online."
  }
  if (query.isPlaceholderData || !ready || folderLocked || flat) {
    return undefined
  }
  return listSummary(total, pageSize, sections?.length ?? 0)
}

function ListLoadProblem({
  list: { query, folderResult },
  retryRef,
}: {
  list: ListedDashboards
  retryRef: RefObject<HTMLButtonElement | null>
}) {
  const failed = query.isError ? query : folderResult
  if (!failed.isError) return null
  return (
    <div className="mb-4">
      <LoadProblem
        title={couldNotLoad(query.isError ? "dashboards" : "folders")}
        detail={loadProblemText(failed.error)}
        retrying={failed.isFetching}
        onRetry={() => void failed.refetch()}
        retryRef={retryRef}
      />
    </div>
  )
}

function isPending({ query, refilling, folderResult }: ListedDashboards) {
  return query.isPending || refilling || folderResult.isPending
}

type ListTableProps = {
  labelledBy: string
  search: ListSearch
  list: ListedDashboards
  listRows: ReturnType<typeof useListRows>
  folderLocked: boolean
  regionRef: RefObject<HTMLDivElement | null>
  onNavigate: (page: number) => void
}

function ListTable({
  labelledBy,
  search,
  list,
  listRows,
  folderLocked,
  regionRef,
  onNavigate,
}: ListTableProps) {
  const { page, pageSize, total, query, clampTo, flat } = list
  return (
    <DataGrid
      labelledBy={labelledBy}
      ref={regionRef}
      busy={isPending(list) || query.isPlaceholderData || clampTo !== null}
      rows={listRows.rows}
      columns={flat && !folderLocked ? flatColumns : groupedColumns}
      rowId={dashboardRowId}
      fullWidthRow={listRows.folderRow}
      pager={
        <Pager
          state={offsetPageState({ page, pageSize, total })}
          noun="dashboards"
          qualifier=""
          busy={query.isFetching}
          navigation={{
            kind: "links",
            search: (target, size) =>
              pageSearch(
                { ...search, page_size: searchPageSize(size) },
                target
              ),
            onNavigate,
          }}
        />
      }
    />
  )
}

type Props = {
  labelledBy: string
  search: ListSearch
  onSearchChange: (next: ListSearch) => void
  folderId?: string
}

export function DashboardList({
  labelledBy,
  search: given,
  onSearchChange,
  folderId,
}: Props) {
  const { principal } = useRouteContext({ from: "/_authed" })
  useDashboardListLive()
  const folderLocked = folderId !== undefined
  const search = folderLocked ? inFolder(given) : given
  const list = useListedDashboards(search, folderId)
  const { dashboards } = list
  const healthIds = useMemo(
    () => dashboards.map((dashboard) => dashboard.id),
    [dashboards]
  )
  const listRows = useListRows(list, folderLocked)
  const moveTargets = moveChoices(list.allFolders ?? [], null).filter(
    (folder) => folder.id !== folderId
  )
  const bulk = useBulkSelection(
    JSON.stringify([search, list.page, list.pageSize, folderId]),
    dashboards,
    moveTargets.length > 0 && !list.query.isPlaceholderData
  )
  const [resetKey, setResetKey] = useState(0)
  const { regionRef, retryRef, onNavigate } = usePageFocus(
    search,
    list,
    onSearchChange
  )
  const onFilterChange = useCallback(
    (next: ListSearch) => onSearchChange(withoutPage(next)),
    [onSearchChange]
  )

  const empty = emptyListOf(list, folderLocked)
  const showTable =
    isPending(list) || list.clampTo !== null || (list.ready && empty === null)
  const mayRepair = roleAtLeast(principal.role, "editor")

  if (search.kind === importedFilter) {
    return (
      <>
        <FilterRow
          key={resetKey}
          search={search}
          onSearchChange={onFilterChange}
          summary={undefined}
          folderLocked={folderLocked}
          offerImported
        />
        {mayRepair ? (
          <RepairQueue
            folderId={folderId ?? search.folder ?? null}
            search={search}
          />
        ) : null}
      </>
    )
  }

  return (
    <ListHealthProvider ids={healthIds}>
      <>
        {empty === "no dashboards" ? null : (
          <FilterRow
            key={resetKey}
            search={search}
            onSearchChange={onFilterChange}
            summary={summaryOf(list, folderLocked)}
            selection={
              bulk.selectedDashboards.length > 0 ? (
                <BulkMoveBar
                  selected={bulk.selectedDashboards}
                  targets={moveTargets}
                  onClear={bulk.clear}
                  onMoved={(moved) => {
                    bulk.unselect(moved)
                    regionRef.current?.focus({ preventScroll: true })
                  }}
                />
              ) : undefined
            }
            folderLocked={folderLocked}
            offerImported={mayRepair}
          />
        )}
        <ListLoadProblem list={list} retryRef={retryRef} />
        <EmptyList
          empty={empty}
          list={list}
          search={search}
          folderLocked={folderLocked}
          onClear={() => {
            setResetKey((key) => key + 1)
            onSearchChange({})
          }}
        />
        {showTable ? (
          <ListSelectionProvider value={bulk.selection}>
            <ListTable
              labelledBy={labelledBy}
              search={search}
              list={list}
              listRows={listRows}
              folderLocked={folderLocked}
              regionRef={regionRef}
              onNavigate={onNavigate}
            />
          </ListSelectionProvider>
        ) : null}
      </>
    </ListHealthProvider>
  )
}
