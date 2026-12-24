import { useId, useRef } from "react"
import { Link } from "@tanstack/react-router"
import { useQuery } from "@tanstack/react-query"
import { SettingsIcon } from "lucide-react"

import { ApiError, loadProblemText } from "@/api/errors"
import { LoadProblem } from "@/components/load-problem"
import { PageHeader } from "@/components/page-header"
import { Button, buttonVariants } from "@/components/ui/button"
import { Skeleton } from "@/components/ui/skeleton"
import { DashboardList } from "@/dashboards/dashboard-list"
import type { ListSearch } from "@/dashboards/list-filters"
import { couldNotLoad } from "@/lib/copy"
import { useDocumentTitle } from "@/lib/document-title"
import { TopRowTitle, topRowTitleClass } from "@/shell/top-row-title"
import { cn } from "@/lib/utils"
import { SidePanel } from "@/shell/side-panel"

import { FolderObservations } from "./folder-observations"
import { FolderSavedSearches } from "./folder-saved-searches"
import { FolderSettingsBody } from "./folder-settings"
import { folderQuery } from "./queries"

type Props = {
  folderId: string
  search: Omit<ListSearch, "folder">
  onSearchChange: (next: ListSearch) => void
  settingsOpen: boolean
  onSettings: (open: boolean) => void
  dashboardsView?: { heading: string; documentTitle: string }
}

function isMissing(error: unknown): boolean {
  return (
    error instanceof ApiError && (error.status === 404 || error.status === 400)
  )
}

export function FolderPage({
  folderId,
  search,
  onSearchChange,
  settingsOpen,
  onSettings,
  dashboardsView,
}: Props) {
  const headingId = useId()
  const settingsButton = useRef<HTMLButtonElement>(null)
  const query = useQuery(folderQuery(folderId))
  const folder = query.data
  const name = folder?.title ?? "Folder"
  useDocumentTitle(dashboardsView?.documentTitle ?? `${name} - Observebase`)

  const crumb = (
    <TopRowTitle>
      <span aria-current="page" className={topRowTitleClass}>
        {name}
      </span>
    </TopRowTitle>
  )

  if (folder === undefined && query.isError) {
    return (
      <>
        {crumb}
        {isMissing(query.error) ? (
          <FolderNotFound />
        ) : (
          <LoadProblem
            title={couldNotLoad("this folder")}
            detail={loadProblemText(query.error)}
            retrying={query.isFetching}
            onRetry={() => void query.refetch()}
          />
        )}
      </>
    )
  }

  return (
    <>
      {folder === undefined ? (
        <>
          {crumb}
          <Skeleton className="mb-4 h-12 w-64 max-w-full" />
        </>
      ) : (
        <PageHeader
          headingId={headingId}
          title={dashboardsView?.heading ?? folder.title}
          actions={
            folder.permissions.manage ? (
              <Button
                ref={settingsButton}
                variant="outline"
                aria-expanded={settingsOpen}
                onClick={() => onSettings(true)}
              >
                <SettingsIcon aria-hidden="true" />
                Folder settings
              </Button>
            ) : null
          }
        />
      )}
      <DashboardList
        labelledBy={headingId}
        search={search}
        onSearchChange={onSearchChange}
        folderId={folderId}
      />
      {folder === undefined ? null : (
        <>
          {dashboardsView === undefined ? (
            <FolderObservations folderId={folderId} />
          ) : null}
          <FolderSavedSearches folderId={folderId} />
        </>
      )}
      {folder !== undefined && settingsOpen ? (
        <SidePanel
          title="Folder settings"
          onClose={() => onSettings(false)}
          trigger={settingsButton}
        >
          <FolderSettingsBody folder={folder} />
        </SidePanel>
      ) : null}
    </>
  )
}

function FolderNotFound() {
  return (
    <div className="flex flex-col items-center justify-center gap-4 p-6 text-center">
      <h1 className="text-2xl font-semibold">Folder not found</h1>
      <p className="text-sm text-muted-foreground">
        Folder not found. It may have been deleted, or you do not have access.
      </p>
      <Link
        to="/dashboards"
        className={cn(buttonVariants({ variant: "outline" }))}
      >
        Back to dashboards
      </Link>
    </div>
  )
}
