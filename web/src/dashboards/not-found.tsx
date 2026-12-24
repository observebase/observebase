import { Link, useParams } from "@tanstack/react-router"

import { buttonVariants } from "@/components/ui/button"
import { useDocumentTitle } from "@/lib/document-title"
import { cn } from "@/lib/utils"
import { ThemeSwitch } from "@/shell/theme-switch"

import { DashboardTopRow } from "./dashboard-top-row"
import { deletedText, useDeletedBy } from "./live/deleted-store"

function DashboardNotice({
  title,
  heading,
  text,
}: {
  title: string
  heading: string
  text: string
}) {
  useDocumentTitle(`${heading} - Observebase`)
  return (
    <div className="flex min-h-svh flex-col bg-background text-foreground">
      <DashboardTopRow
        title={title}
        madeBy={null}
        versionControl={null}
        tools={[{ key: "theme", row: <ThemeSwitch /> }]}
      />
      <main className="flex flex-1 flex-col items-center justify-center gap-4 p-6 text-center">
        <h2 className="text-2xl font-semibold">{heading}</h2>
        <p className="text-sm text-muted-foreground">{text}</p>
        <Link
          to="/dashboards"
          className={cn(buttonVariants({ variant: "outline" }))}
        >
          Back to dashboards
        </Link>
      </main>
    </div>
  )
}

export function DashboardNotFound() {
  const { dashboardId = "" } = useParams({ strict: false })
  const deletedBy = useDeletedBy(dashboardId)
  if (deletedBy !== undefined) {
    return (
      <DashboardNotice
        title="Deleted"
        heading="Dashboard deleted"
        text={deletedText(deletedBy)}
      />
    )
  }
  return (
    <DashboardNotice
      title="Not found"
      heading="Dashboard not found"
      text="It does not exist, or you cannot see it."
    />
  )
}
