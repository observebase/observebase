import { useCallback, useMemo, useState } from "react"

import { skeletonRows } from "@/components/data-grid/skeleton-cell"
import { FolderHeaderRow } from "@/folders/folder-header-row"

import type { DashboardRow, DashboardSummary } from "./dashboard-columns"
import { dashboardCountText, type FolderSection } from "./folder-groups"
import type { ListedDashboards } from "./use-listed-dashboards"

const skeletonCount = 5
const skeleton = skeletonRows(skeletonCount)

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

export function useListRows(
  { ready, sections, dashboards }: ListedDashboards,
  folderLocked: boolean
) {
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
  return { rows, folderRow }
}
