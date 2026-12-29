import { useQuery } from "@tanstack/react-query"
import { useMemo } from "react"

import { api } from "@/api/client"
import { unwrap } from "@/api/errors"
import { dashboardKeys } from "@/api/keys"
import { foldersQuery, type Folder } from "@/folders/queries"
import { importedFilter } from "@/health/health-labels"
import { defaultPageSize, type PageSize } from "@/lib/paging"

import { groupPage } from "./folder-groups"
import {
  foldersToBrowse,
  hasFilters,
  leavesOutAudit,
  toFilters,
  type ListSearch,
} from "./list-filters"
import { listOffset, pageOutOfRange, withOffset } from "./list-pages"
import { useListWithMoves } from "./pending-moves"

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

function useFoldersToList(
  allFolders: Folder[] | undefined,
  folderId: string | undefined,
  hideAudit: boolean
) {
  return useMemo(() => {
    const folders =
      folderId === undefined
        ? allFolders
        : allFolders?.filter((folder) => folder.id === folderId)
    return hideAudit && folders !== undefined
      ? foldersToBrowse(folders, undefined)
      : folders
  }, [allFolders, folderId, hideAudit])
}

function usePageOfDashboards(search: ListSearch, folderId: string | undefined) {
  const page = search.page ?? 1
  const pageSize = search.page_size ?? defaultPageSize
  const hideAudit = leavesOutAudit(search, folderId !== undefined)
  const query = useDashboardList(
    folderId === undefined ? search : { ...search, folder: folderId },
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
  const total = (query.data?.total_count ?? 0) - left
  return {
    page,
    pageSize,
    offset: query.data?.offset ?? 0,
    query,
    folderResult,
    dashboards,
    allFolders,
    folders: useFoldersToList(allFolders, folderId, hideAudit),
    total,
    refilling: left > 0 && dashboards.length === 0 && total > 0,
  }
}

export function useListedDashboards(
  search: ListSearch,
  folderId: string | undefined
) {
  const list = usePageOfDashboards(search, folderId)
  const { page, pageSize, offset, query, dashboards, folders, total } = list
  const loaded = query.data !== undefined && !list.refilling
  const settled = loaded && !query.isPlaceholderData
  const clampTo = settled ? pageOutOfRange(page, pageSize, total) : null
  const flat = search.sort !== undefined
  const filtered = hasFilters(search)
  const ready = loaded && folders !== undefined && clampTo === null
  const sections = useMemo(
    () =>
      ready && !flat
        ? groupPage(folders, dashboards, { offset, pageSize, total, filtered })
        : null,
    [ready, flat, folders, dashboards, offset, pageSize, total, filtered]
  )
  return { ...list, flat, filtered, settled, clampTo, ready, sections }
}

export type ListedDashboards = ReturnType<typeof useListedDashboards>
