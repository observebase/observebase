import { useQuery } from "@tanstack/react-query"
import { Link, useRouteContext } from "@tanstack/react-router"
import { SearchIcon } from "lucide-react"
import {
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
  type ReactNode,
} from "react"

import { api } from "@/api/client"
import { unwrap, loadProblemText } from "@/api/errors"
import { dashboardKeys } from "@/api/keys"
import { DataGrid } from "@/components/data-grid/data-grid"
import { skeletonRows } from "@/components/data-grid/skeleton-cell"
import { LoadProblem } from "@/components/load-problem"
import { Pager } from "@/components/pager"
import { StatusLabel } from "@/components/status-label"
import { Button, buttonVariants } from "@/components/ui/button"
import { FolderHeaderRow } from "@/folders/folder-header-row"
import { moveChoices } from "@/folders/move-targets"
import { foldersQuery } from "@/folders/queries"
import { importedFilter } from "@/health/health-labels"
import { ListHealthProvider, useListHealthLoad } from "@/health/list-health"
import { RepairQueue } from "@/import/repair/repair-page"
import { couldNotLoad } from "@/lib/copy"
import {
  defaultPageSize,
  offsetPageState,
  searchPageSize,
  type PageSize,
} from "@/lib/paging"
import { roleAtLeast } from "@/lib/roles"
import { EmptyState } from "@/components/empty-state"
import { cn } from "@/lib/utils"
import { levelLabels } from "@/folders/grants"

import {
  actionsColumn,
  dashboardColumns,
  folderColumn,
  folderColumnWidth,
  type DashboardRow,
  type DashboardSummary,
} from "./dashboard-columns"
import {
  dashboardCountText,
  groupPage,
  hasUsersFolders,
  listSummary,
  type FolderSection,
} from "./folder-groups"
import {
  DatasourceMenu,
  FolderMenu,
  MadeByMenu,
  ProblemMenu,
  TagsMenu,
} from "./list-filter-menus"
import {
  clampQuery,
  foldersToBrowse,
  hasFilters,
  inFolder,
  leavesOutAudit,
  pageSearch,
  toFilters,
  withoutPage,
  type ListSearch,
} from "./list-filters"
import { BulkMoveBar } from "./bulk-move-bar"
import { useDashboardListLive } from "./live/use-dashboards-live"
import { ListSelectionProvider, type ListSelection } from "./list-selection"
import { listOffset, pageOutOfRange, withOffset } from "./list-pages"
import { useListWithMoves } from "./pending-moves"
import { SortMenu } from "./sort-menu"

const skeletonCount = 5
const searchDelayMs = 250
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
const skeleton = skeletonRows(skeletonCount)

function useDashboardList(
  search: ListSearch,
  page: number,
  pageSize: PageSize,
  excludeAudit: boolean
) {
  const filters = { ...toFilters(search), excludeAudit }
  const offset = listOffset(page, pageSize)
  return useQuery({
    queryKey: dashboardKeys.filtered(filters, page, pageSize),
    queryFn: ({ signal }) =>
      api
        .GET("/dashboards", {
          params: {
            query: {
              limit: pageSize,
              offset,
              ...(filters.q === undefined ? {} : { q: filters.q }),
              ...(filters.madeBy === undefined
                ? {}
                : { made_by: filters.madeBy }),
              ...(filters.datasource === undefined
                ? {}
                : { datasource: filters.datasource }),
              ...(filters.tags === undefined ? {} : { tag: filters.tags }),
              ...(filters.folder === undefined
                ? {}
                : { folder: filters.folder }),
              ...(filters.problem === undefined
                ? {}
                : { problem: filters.problem }),
              ...(filters.excludeAudit ? { exclude_audit: true } : {}),
              order: filters.order ?? "folder",
            },
          },
          signal,
        })
        .then(unwrap)
        .then((list) => withOffset(list, offset)),
    enabled: search.kind !== importedFilter,
    staleTime: 15_000,
    placeholderData: (previous) => previous,
  })
}

type FilterRowProps = {
  search: ListSearch
  onSearchChange: (next: ListSearch) => void
  summary: string | undefined
  selection?: ReactNode
  folderLocked: boolean
  offerImported: boolean
}

function FilterRow({
  search,
  onSearchChange,
  summary,
  selection,
  folderLocked,
  offerImported,
}: FilterRowProps) {
  const health = useListHealthLoad()
  const hideAudit = leavesOutAudit(search, folderLocked)
  const [text, setText] = useState(search.q ?? "")
  const emitted = useRef(search.q)
  const typed = text.trim() === "" ? undefined : text.trim()
  const repairQueue = search.kind === importedFilter

  useEffect(() => {
    if (search.q === emitted.current) return
    emitted.current = search.q
    setText(search.q ?? "")
  }, [search.q])

  useEffect(() => {
    if (typed === search.q) return
    const timer = setTimeout(() => {
      emitted.current = typed
      onSearchChange({ ...search, q: typed })
    }, searchDelayMs)
    return () => clearTimeout(timer)
  }, [typed, search, onSearchChange])

  return (
    <div className="relative mb-3">
      <div
        className="flex flex-wrap items-center gap-2"
        inert={selection !== undefined}
      >
        {repairQueue ? null : (
          <>
            <label className="flex h-8 w-[280px] max-w-full items-center gap-2 rounded-control border bg-background px-2.5 focus-within:border-ring focus-within:ring-2 focus-within:ring-ring">
              <SearchIcon
                aria-hidden="true"
                className="size-3.5 flex-none text-muted-foreground"
              />
              <span className="sr-only">Filter dashboards</span>
              <input
                type="text"
                value={text}
                autoComplete="off"
                placeholder="Filter by title or description"
                onChange={(event) => setText(clampQuery(event.target.value))}
                className="min-w-0 flex-1 border-0 bg-transparent text-13 outline-none placeholder:text-muted-foreground narrow:text-base"
              />
            </label>
            <MadeByMenu
              value={search.made_by}
              onChange={(made_by) => onSearchChange({ ...search, made_by })}
            />
            <DatasourceMenu
              excludeAudit={hideAudit}
              value={search.datasource}
              onChange={(datasource) =>
                onSearchChange({ ...search, datasource })
              }
            />
          </>
        )}
        {folderLocked ? null : (
          <FolderMenu
            value={search.folder}
            onChange={(folder) => onSearchChange({ ...search, folder })}
          />
        )}
        <ProblemMenu
          value={search.kind}
          offerImported={offerImported}
          onChange={(kind) => onSearchChange({ ...search, kind })}
        />
        {repairQueue ? null : (
          <>
            <TagsMenu
              excludeAudit={hideAudit}
              value={search.tag}
              onChange={(tag) => onSearchChange({ ...search, tag })}
            />
            <SortMenu
              value={search.sort}
              byFolder={!folderLocked}
              onChange={(sort) => onSearchChange({ ...search, sort })}
            />
          </>
        )}
        <span className="ml-auto flex items-center gap-x-2 text-xs text-muted-foreground">
          <span role="status" className="flex items-center gap-x-2">
            {summary}
            {health.failed ? (
              <StatusLabel tone="warning">{couldNotLoad("health")}</StatusLabel>
            ) : null}
          </span>
          {health.failed ? (
            <Button
              variant="ghost"
              size="xs"
              disabled={health.retrying}
              aria-busy={health.retrying}
              onClick={health.retry}
            >
              Retry
            </Button>
          ) : null}
        </span>
      </div>
      {selection === undefined ? null : (
        <div className="absolute inset-0 flex items-start bg-background">
          {selection}
        </div>
      )}
    </div>
  )
}

const emptyFolderRow = (
  <div className="px-3.5 py-3 pl-11 text-13 text-muted-foreground">
    No dashboards yet
  </div>
)

function folderRowOf(toggle: (folderId: string) => void) {
  return {
    is: (row: DashboardRow) => row.kind === "folder" || row.kind === "empty",
    render: (row: DashboardRow) =>
      row.kind === "folder" ? (
        <FolderHeaderRow
          folder={row.section.folder}
          collapsed={row.collapsed}
          continued={row.section.continued}
          countText={row.countText}
          onToggle={() => toggle(row.section.folder.id)}
        />
      ) : (
        emptyFolderRow
      ),
  }
}

function listRows(
  sections: FolderSection[] | null,
  dashboards: DashboardSummary[],
  collapsed: ReadonlySet<string>,
  folderLocked: boolean
): DashboardRow[] {
  const dashboardRow = (dashboard: DashboardSummary): DashboardRow => ({
    kind: "dashboard",
    id: dashboard.id,
    dashboard,
  })
  if (sections === null) return dashboards.map(dashboardRow)
  return sections.flatMap((section): DashboardRow[] => {
    const isCollapsed = !folderLocked && collapsed.has(section.folder.id)
    const header: DashboardRow[] = folderLocked
      ? []
      : [
          {
            kind: "folder",
            id: `folder:${section.folder.id}`,
            section,
            collapsed: isCollapsed,
            countText:
              section.count === null ? null : dashboardCountText(section.count),
          },
        ]
    if (isCollapsed) return header
    if (section.empty) {
      return [...header, { kind: "empty", id: `empty:${section.folder.id}` }]
    }
    return [...header, ...section.rows.map(dashboardRow)]
  })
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
  const page = search.page ?? 1
  const pageSize = search.page_size ?? defaultPageSize
  const hideAudit = leavesOutAudit(search, folderLocked)
  const query = useDashboardList(
    folderLocked ? { ...search, folder: folderId } : search,
    page,
    pageSize,
    hideAudit
  )
  const folderResult = useQuery(foldersQuery())
  const {
    dashboards,
    folders: allFolders,
    left,
  } = useListWithMoves(
    query.data?.dashboards,
    folderResult.data,
    folderId ?? search.folder
  )
  const healthIds = useMemo(
    () => dashboards.map((dashboard) => dashboard.id),
    [dashboards]
  )
  const total = (query.data?.total_count ?? 0) - left
  const refilling = left > 0 && dashboards.length === 0 && total > 0
  const dataOffset = query.data?.offset ?? 0
  const flat = search.sort !== undefined
  const columns = flat && !folderLocked ? flatColumns : groupedColumns
  const folders = useMemo(
    () =>
      folderLocked
        ? allFolders?.filter((folder) => folder.id === folderId)
        : allFolders,
    [allFolders, folderLocked, folderId]
  )
  const listedFolders = useMemo(
    () =>
      hideAudit && folders !== undefined
        ? foldersToBrowse(folders, undefined)
        : folders,
    [hideAudit, folders]
  )
  const readOnlyFolder = folders?.find(
    (folder) => folderLocked && !folder.permissions.edit
  )
  const filtered = hasFilters(search)
  const loaded = query.data !== undefined && !refilling
  const settled = loaded && !query.isPlaceholderData
  const clampTo = settled ? pageOutOfRange(page, pageSize, total) : null
  const sections = useMemo(
    () =>
      !flat && loaded && listedFolders !== undefined && clampTo === null
        ? groupPage(listedFolders, dashboards, {
            offset: dataOffset,
            pageSize,
            total,
            filtered,
          })
        : null,
    [
      flat,
      loaded,
      listedFolders,
      clampTo,
      dashboards,
      dataOffset,
      pageSize,
      total,
      filtered,
    ]
  )
  const ready = flat
    ? loaded && listedFolders !== undefined && clampTo === null
    : sections !== null
  const rowCount = flat ? dashboards.length : (sections?.length ?? 0)
  const [collapsed, setCollapsed] = useState<ReadonlySet<string>>(new Set())
  const toggleFolder = useCallback(
    (folderId: string) =>
      setCollapsed((current) => {
        const next = new Set(current)
        if (!next.delete(folderId)) next.add(folderId)
        return next
      }),
    []
  )
  const rows = useMemo(
    () =>
      ready
        ? listRows(sections, dashboards, collapsed, folderLocked)
        : skeleton,
    [ready, sections, dashboards, collapsed, folderLocked]
  )
  const folderRow = useMemo(() => folderRowOf(toggleFolder), [toggleFolder])
  const selectionScope = JSON.stringify([search, page, pageSize, folderId])
  const [chosen, setChosen] = useState<{
    scope: string
    ids: ReadonlySet<string>
  }>({ scope: selectionScope, ids: new Set() })
  const moveTargets = moveChoices(allFolders ?? [], null).filter(
    (folder) => folder.id !== folderId
  )
  const canMoveInBulk = moveTargets.length > 0
  const selectable = useMemo(
    () =>
      canMoveInBulk && !query.isPlaceholderData
        ? dashboards
            .filter((dashboard) => dashboard.permissions.edit)
            .map((dashboard) => dashboard.id)
        : [],
    [canMoveInBulk, query.isPlaceholderData, dashboards]
  )
  const selected = useMemo(
    () =>
      chosen.scope === selectionScope
        ? new Set(selectable.filter((id) => chosen.ids.has(id)))
        : new Set<string>(),
    [chosen, selectionScope, selectable]
  )
  const selection: ListSelection | null =
    selectable.length === 0
      ? null
      : {
          selectable,
          selected,
          toggle: (id) => {
            const ids = new Set(selected)
            if (!ids.delete(id)) ids.add(id)
            setChosen({ scope: selectionScope, ids })
          },
          togglePage: () =>
            setChosen({
              scope: selectionScope,
              ids:
                selected.size === selectable.length
                  ? new Set()
                  : new Set(selectable),
            }),
        }
  const selectedDashboards = dashboards.filter((dashboard) =>
    selected.has(dashboard.id)
  )
  const noDashboards =
    listedFolders !== undefined &&
    loaded &&
    dashboards.length === 0 &&
    !query.isPlaceholderData &&
    !filtered &&
    clampTo === null &&
    (folderLocked || !hasUsersFolders(listedFolders))
  const empty = ready && (noDashboards || rowCount === 0)
  const [resetKey, setResetKey] = useState(0)
  const pending = query.isPending || refilling || folderResult.isPending
  const showTable = pending || clampTo !== null || (ready && !empty)
  const failedQuery = query.isError
    ? query
    : folderResult.isError
      ? folderResult
      : null
  const regionRef = useRef<HTMLDivElement>(null)
  const retryRef = useRef<HTMLButtonElement>(null)
  const focusIntent = useRef<number | null>(null)

  const { q, made_by: madeBy, datasource, folder, kind, sort } = search
  const tags = search.tag?.join(",")
  useEffect(() => {
    focusIntent.current = null
  }, [q, madeBy, datasource, tags, folder, kind, sort])

  useEffect(() => {
    if (clampTo === null) return
    focusIntent.current = null
    onSearchChange(pageSearch(search, clampTo))
  }, [clampTo, search, onSearchChange])

  const failed = query.isError
  useEffect(() => {
    if (focusIntent.current !== page) return
    if (failed) {
      focusIntent.current = null
      retryRef.current?.focus()
    } else if (settled && clampTo === null) {
      focusIntent.current = null
      regionRef.current?.focus({ preventScroll: true })
      regionRef.current?.scrollIntoView({ block: "start" })
    }
  }, [page, failed, settled, clampTo])

  const onNavigate = (target: number) => {
    focusIntent.current = target
  }
  const onFilterChange = useCallback(
    (next: ListSearch) => onSearchChange(withoutPage(next)),
    [onSearchChange]
  )

  const summary = query.isPaused
    ? "Offline. The list loads when you are back online."
    : query.isPlaceholderData || !ready
      ? undefined
      : folderLocked || flat
        ? undefined
        : listSummary(total, pageSize, sections?.length ?? 0)

  const offerImported =
    roleAtLeast(principal.role, "editor") || kind === importedFilter
  const kindOnly =
    kind !== undefined && !hasFilters({ ...search, kind: undefined })

  if (kind === importedFilter) {
    return (
      <>
        <FilterRow
          key={resetKey}
          search={search}
          onSearchChange={onFilterChange}
          summary={undefined}
          folderLocked={folderLocked}
          offerImported={offerImported}
        />
        {roleAtLeast(principal.role, "editor") ? (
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
        {noDashboards ? null : (
          <FilterRow
            key={resetKey}
            search={search}
            onSearchChange={onFilterChange}
            summary={summary}
            selection={
              selectedDashboards.length > 0 ? (
                <BulkMoveBar
                  selected={selectedDashboards}
                  targets={moveTargets}
                  onClear={() =>
                    setChosen({ scope: selectionScope, ids: new Set() })
                  }
                  onMoved={(moved) => {
                    const left = new Set(selected)
                    for (const id of moved) left.delete(id)
                    setChosen({ scope: selectionScope, ids: left })
                    regionRef.current?.focus({ preventScroll: true })
                  }}
                />
              ) : undefined
            }
            folderLocked={folderLocked}
            offerImported={offerImported}
          />
        )}
        {failedQuery === null ? null : (
          <div className="mb-4">
            <LoadProblem
              title={
                failedQuery === query
                  ? couldNotLoad("dashboards")
                  : couldNotLoad("folders")
              }
              detail={loadProblemText(failedQuery.error)}
              retrying={failedQuery.isFetching}
              onRetry={() => void failedQuery.refetch()}
              retryRef={retryRef}
            />
          </div>
        )}
        {empty ? (
          noDashboards && readOnlyFolder !== undefined ? (
            <EmptyState title="No dashboards yet">
              {`Your access: ${levelLabels[readOnlyFolder.level]}. Someone with Edit on ${readOnlyFolder.title} adds dashboards here.`}
            </EmptyState>
          ) : noDashboards ? (
            <EmptyState
              title="No dashboards yet"
              docs="get-started/first-dashboard"
              action={
                <div className="flex gap-2">
                  <Link
                    to="/ask"
                    className={cn(buttonVariants({ variant: "outline" }))}
                  >
                    Open the chat
                  </Link>
                  <Link
                    to="/import"
                    className={cn(buttonVariants({ variant: "outline" }))}
                  >
                    Import from Grafana
                  </Link>
                </div>
              }
            />
          ) : (
            <EmptyState
              title={
                kindOnly
                  ? kind === "any"
                    ? "Every dashboard passed its last check."
                    : "No dashboard has this problem."
                  : "No dashboards match these filters."
              }
              tone={kindOnly && kind === "any" ? "ok" : "default"}
              action={
                <Button
                  variant="outline"
                  onClick={() => {
                    setResetKey((key) => key + 1)
                    onSearchChange({})
                  }}
                >
                  Clear filters
                </Button>
              }
            />
          )
        ) : null}
        {showTable ? (
          <ListSelectionProvider value={selection}>
            <DataGrid
              labelledBy={labelledBy}
              ref={regionRef}
              busy={pending || query.isPlaceholderData || clampTo !== null}
              rows={rows}
              columns={columns}
              rowId={dashboardRowId}
              fullWidthRow={folderRow}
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
                        {
                          ...search,
                          page_size: searchPageSize(size),
                        },
                        target
                      ),
                    onNavigate,
                  }}
                />
              }
            />
          </ListSelectionProvider>
        ) : null}
      </>
    </ListHealthProvider>
  )
}
