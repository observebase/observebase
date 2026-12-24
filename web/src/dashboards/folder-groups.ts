import { levelLabels } from "@/folders/grants"
import type { Folder } from "@/folders/queries"

import type { DashboardSummary } from "./dashboard-columns"
import { pageCountOf } from "./list-pages"

export type FolderSection = {
  folder: Folder
  rows: DashboardSummary[]
  empty: boolean
  continued: boolean
  count: number | null
}

function rowsByFolder(
  rows: DashboardSummary[]
): Map<string, DashboardSummary[]> {
  const byFolder = new Map<string, DashboardSummary[]>()
  for (const row of rows) {
    const group = byFolder.get(row.folder.id)
    if (group === undefined) byFolder.set(row.folder.id, [row])
    else group.push(row)
  }
  return byFolder
}

export function groupPage(
  folders: Folder[],
  rows: DashboardSummary[],
  page: { offset: number; pageSize: number; total: number; filtered: boolean }
): FolderSection[] {
  const { offset, pageSize, total, filtered } = page
  const counted = folders.reduce(
    (sum, folder) => sum + folder.dashboard_count,
    0
  )
  const exact = !filtered && counted === total
  const wholeResultOnPage = filtered && offset === 0 && rows.length >= total
  const pageEnd = offset + pageSize
  const byFolder = rowsByFolder(rows)
  const sections: FolderSection[] = []
  let start = 0
  for (const folder of folders) {
    const onPage = byFolder.get(folder.id) ?? []
    const count = filtered
      ? wholeResultOnPage
        ? onPage.length
        : null
      : folder.dashboard_count
    if (onPage.length > 0) {
      sections.push({
        folder,
        rows: onPage,
        empty: false,
        continued: exact && start < offset,
        count,
      })
    } else if (
      exact &&
      folder.dashboard_count === 0 &&
      start >= offset &&
      (start < pageEnd || pageEnd >= total)
    ) {
      sections.push({
        folder,
        rows: [],
        empty: true,
        continued: false,
        count,
      })
    }
    start += folder.dashboard_count
  }
  return sections
}

export function hasUsersFolders(folders: Folder[]): boolean {
  return folders.some((folder) => !folder.general && !folder.personal)
}

export function accessSummary(folder: Folder): string {
  if (folder.personal) {
    return folder.own || folder.created_by === null
      ? "Only you"
      : `Only ${folder.created_by.name} and Superusers`
  }
  if (folder.admins_only) return "Admins only"
  if (!folder.restricted) return "Everyone, by role"
  const names = folder.grantees.join(", ")
  const more = folder.grantee_count - folder.grantees.length
  return more > 0
    ? `Restricted: ${names}, and ${more} more`
    : `Restricted: ${names}`
}

export function yourAccessText(folder: Folder): string | null {
  return folder.restricted && !folder.personal
    ? `Your access: ${levelLabels[folder.level]}`
    : null
}

function plural(n: number, noun: string): string {
  return `${n} ${noun}${n === 1 ? "" : "s"}`
}

export function dashboardCountText(n: number): string {
  return plural(n, "dashboard")
}

export function listSummary(
  total: number,
  pageSize: number,
  folderCount: number
): string | undefined {
  return total > 0 && pageCountOf(total, pageSize) === 1
    ? plural(folderCount, "folder")
    : undefined
}
