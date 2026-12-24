import { useCallback, useId, useState } from "react"
import { createFileRoute, Link, useRouteContext } from "@tanstack/react-router"
import { FolderPlusIcon, Trash2Icon } from "lucide-react"
import { toast } from "sonner"

import { PageHeader } from "@/components/page-header"
import { Button, buttonVariants } from "@/components/ui/button"
import { CreateDashboardMenu } from "@/dashboards/create-dashboard-menu"
import { DashboardList } from "@/dashboards/dashboard-list"
import { validateListSearch, type ListSearch } from "@/dashboards/list-filters"
import { NewFolderDialog } from "@/folders/new-folder-dialog"
import {
  HealthCheckAction,
  ListHealthSummary,
  useListHealth,
} from "@/health/list-health-header"
import { useDocumentTitle } from "@/lib/document-title"
import { roleAtLeast } from "@/lib/roles"
import { cn } from "@/lib/utils"

export const Route = createFileRoute("/_authed/_shell/dashboards/")({
  staticData: { crumbs: [{ label: "Dashboards" }] },
  validateSearch: validateListSearch,
  component: DashboardsPage,
})

function DashboardsPage() {
  const headingId = useId()
  const search = Route.useSearch()
  const navigate = Route.useNavigate()
  const { principal } = useRouteContext({ from: "/_authed" })
  const [creatingFolder, setCreatingFolder] = useState(false)
  const onSearchChange = useCallback(
    (next: ListSearch) => void navigate({ search: next, replace: true }),
    [navigate]
  )
  const health = useListHealth(search.folder ?? null)
  useDocumentTitle("Dashboards - Observebase")
  return (
    <>
      <PageHeader
        headingId={headingId}
        title="Dashboards"
        actions={
          <>
            <HealthCheckAction health={health} />
            <Link
              to="/trash"
              className={cn(buttonVariants({ variant: "outline" }))}
            >
              <Trash2Icon aria-hidden="true" />
              Trash
            </Link>
            {roleAtLeast(principal.role, "editor") ? (
              <Button variant="outline" onClick={() => setCreatingFolder(true)}>
                <FolderPlusIcon aria-hidden="true" />
                New folder
              </Button>
            ) : null}
            <CreateDashboardMenu />
          </>
        }
      />
      <NewFolderDialog
        open={creatingFolder}
        onOpenChange={setCreatingFolder}
        onCreated={(folder) => toast.success(`Created folder ${folder.title}`)}
      />
      <ListHealthSummary health={health} />
      <DashboardList
        labelledBy={headingId}
        search={search}
        onSearchChange={onSearchChange}
      />
    </>
  )
}
