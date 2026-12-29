import { useCallback, useEffect, useState } from "react"
import { useQuery, useQueryClient } from "@tanstack/react-query"
import { Link, createFileRoute } from "@tanstack/react-router"

import { ApiError } from "@/api/errors"
import { DashboardNotFound } from "@/dashboards/not-found"
import { useDashboardEvents } from "@/dashboards/live/use-dashboard-events"
import { latestDashboardQuery } from "@/dashboards/queries"
import { dashboardSearchFromBack } from "@/dashboards/search"
import { validateHistorySearch } from "@/history/search"
import { VersionDiff } from "@/history/version-diff"
import { VersionList } from "@/history/version-list"
import { dashboardLink } from "@/lib/links"
import { InboxPanel } from "@/inbox/inbox-panel"
import { CommandPalette } from "@/shell/command-palette"
import { TopRowInboxBell } from "@/shell/inbox-bell"
import { topRowTitleClass } from "@/shell/top-row-title"
import { cn } from "@/lib/utils"
import { PhoneBar } from "@/shell/phone-bar"
import { Sidebar } from "@/shell/sidebar"

type FocusRequest = { from: number; to: number }

const crumbClass =
  "shrink-0 rounded-control text-muted-foreground no-underline outline-none hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring narrow:hidden"

function Separator() {
  return (
    <span
      aria-hidden="true"
      className="shrink-0 text-muted-foreground narrow:hidden"
    >
      /
    </span>
  )
}

export const Route = createFileRoute("/_authed/d/$dashboardId/versions")({
  validateSearch: validateHistorySearch,
  loader: async ({ context, params }) => {
    await context.queryClient.query({
      ...latestDashboardQuery(context.queryClient, params.dashboardId),
      staleTime: "static",
    })
  },
  errorComponent: ({ error }) => {
    if (
      error instanceof ApiError &&
      (error.status === 404 || error.status === 400)
    ) {
      return <DashboardNotFound />
    }
    throw error
  },
  component: HistoryRoute,
})

function HistoryRoute() {
  const { dashboardId } = Route.useParams()
  const search = Route.useSearch()
  const navigate = Route.useNavigate()
  const queryClient = useQueryClient()
  const latest = useQuery(latestDashboardQuery(queryClient, dashboardId))
  const latestVersion = latest.data?.dashboard.latest_version ?? 0
  const [focusRequest, setFocusRequest] = useState<FocusRequest | null>(null)
  useDashboardEvents(dashboardId, { toastVersions: false })
  const title = latest.data?.dashboard.title
  const folder = latest.data?.dashboard.folder

  useEffect(() => {
    if (title === undefined) return
    const previous = document.title
    document.title = `Versions of ${title} - Observebase`
    return () => {
      document.title = previous
    }
  }, [title])

  const onCompare = useCallback(
    (version: number) => {
      const range = { from: version - 1, to: version }
      setFocusRequest(range)
      void navigate({ search: (previous) => ({ ...previous, ...range }) })
    },
    [navigate]
  )

  const onRange = useCallback(
    (range: { from: number; to: number }) => {
      setFocusRequest(null)
      void navigate({
        search: (previous) => ({ ...previous, ...range }),
        replace: true,
      })
    },
    [navigate]
  )

  const onFocused = useCallback(() => setFocusRequest(null), [])

  const onRestored = useCallback(() => {
    void navigate({
      ...dashboardLink(dashboardId, title),
      search: dashboardSearchFromBack(search.back, { dropVersion: true }),
    })
  }, [navigate, dashboardId, title, search.back])

  const showDiff =
    search.from !== undefined || search.to !== undefined || latestVersion >= 2

  return (
    <div className="flex min-h-svh bg-chrome">
      <Sidebar alwaysCollapsed />
      <div className="flex min-w-0 flex-1 flex-col bg-background text-foreground">
        <PhoneBar title={title ? `Versions of ${title}` : "Versions"} />
        <CommandPalette />
        <header className="flex min-h-header items-center justify-between gap-x-4 px-6 py-[9px] narrow:px-4 beside-toggle:pl-[52px]">
          <nav
            aria-label="Breadcrumb"
            className="flex min-h-8 min-w-0 items-center gap-2 text-13"
          >
            <Link to="/dashboards" className={crumbClass}>
              Dashboards
            </Link>
            <Separator />
            {folder ? (
              <>
                <Link
                  to="/dashboards"
                  search={{ folder: folder.id }}
                  title={folder.title}
                  className={cn(crumbClass, "max-w-[24ch] truncate")}
                >
                  {folder.title}
                </Link>
                <Separator />
              </>
            ) : null}
            <Link
              {...dashboardLink(dashboardId, title)}
              search={dashboardSearchFromBack(search.back)}
              title={title}
              className={cn(
                crumbClass,
                "max-w-[40ch] truncate narrow:inline-block"
              )}
            >
              {title ?? "Dashboard"}
            </Link>
            <Separator />
            <h1
              aria-current="page"
              className={cn(topRowTitleClass, "narrow:sr-only")}
            >
              Versions
            </h1>
          </nav>
          <div className="ml-auto">
            <TopRowInboxBell />
          </div>
        </header>
        <main className="mx-auto w-full max-w-5xl p-6">
          <VersionList
            dashboardId={dashboardId}
            latestVersion={latestVersion}
            back={search.back}
            search={search}
            onCompare={onCompare}
            onRestored={onRestored}
          />
          {showDiff && latestVersion > 0 ? (
            <VersionDiff
              dashboardId={dashboardId}
              latestVersion={latestVersion}
              from={search.from}
              to={search.to}
              focusRequest={focusRequest}
              onFocused={onFocused}
              onChange={onRange}
            />
          ) : null}
        </main>
      </div>
      <div className="sticky top-0 flex h-svh empty:hidden">
        <InboxPanel />
      </div>
    </div>
  )
}
