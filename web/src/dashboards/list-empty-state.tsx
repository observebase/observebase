import { Link } from "@tanstack/react-router"

import { EmptyState } from "@/components/empty-state"
import { Button, buttonVariants } from "@/components/ui/button"
import { levelLabels } from "@/folders/grants"
import type { Folder } from "@/folders/queries"
import { cn } from "@/lib/utils"

import { hasUsersFolders } from "./folder-groups"
import { hasFilters, type ListSearch } from "./list-filters"
import type { ListedDashboards } from "./use-listed-dashboards"

type Empty = "no dashboards" | "no matches" | null

export function emptyListOf(
  { ready, settled, filtered, flat, ...list }: ListedDashboards,
  folderLocked: boolean
): Empty {
  if (!ready) return null
  const { dashboards, folders = [], sections } = list
  if (
    settled &&
    dashboards.length === 0 &&
    !filtered &&
    (folderLocked || !hasUsersFolders(folders))
  ) {
    return "no dashboards"
  }
  const rowCount = flat ? dashboards.length : (sections?.length ?? 0)
  return rowCount === 0 ? "no matches" : null
}

function NoDashboards({
  readOnlyFolder,
}: {
  readOnlyFolder: Folder | undefined
}) {
  if (readOnlyFolder !== undefined) {
    return (
      <EmptyState title="No dashboards yet">
        {`Your access: ${levelLabels[readOnlyFolder.level]}. Someone with Edit on ${readOnlyFolder.title} adds dashboards here.`}
      </EmptyState>
    )
  }
  return (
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
  )
}

function noMatchTitle(search: ListSearch): string {
  const kindOnly =
    search.kind !== undefined && !hasFilters({ ...search, kind: undefined })
  if (!kindOnly) return "No dashboards match these filters."
  return search.kind === "any"
    ? everyDashboardPassed
    : "No dashboard has this problem."
}

const everyDashboardPassed = "Every dashboard passed its last check."

function NoMatches({
  search,
  onClear,
}: {
  search: ListSearch
  onClear: () => void
}) {
  const title = noMatchTitle(search)
  return (
    <EmptyState
      title={title}
      tone={title === everyDashboardPassed ? "ok" : "default"}
      action={
        <Button variant="outline" onClick={onClear}>
          Clear filters
        </Button>
      }
    />
  )
}

export function EmptyList({
  empty,
  list,
  search,
  folderLocked,
  onClear,
}: {
  empty: Empty
  list: ListedDashboards
  search: ListSearch
  folderLocked: boolean
  onClear: () => void
}) {
  if (empty === null) return null
  if (empty === "no matches") {
    return <NoMatches search={search} onClear={onClear} />
  }
  const readOnlyFolder = folderLocked
    ? list.folders?.find((folder) => !folder.permissions.edit)
    : undefined
  return <NoDashboards readOnlyFolder={readOnlyFolder} />
}
