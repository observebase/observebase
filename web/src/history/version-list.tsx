import { useMemo } from "react"
import { useQuery } from "@tanstack/react-query"
import { Link } from "@tanstack/react-router"

import { AuthorMark } from "@/components/author-mark"
import { markOf } from "@/lib/author"
import { BylineName } from "@/components/byline-name"
import { DataGrid, type DataGridColumn } from "@/components/data-grid/data-grid"
import {
  dataCell,
  skeletonRows,
  type SkeletonRow,
} from "@/components/data-grid/skeleton-cell"
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert"
import { Badge } from "@/components/ui/badge"
import { Button, buttonVariants } from "@/components/ui/button"
import { Pager } from "@/components/pager"
import { dashboardSearchFromBack } from "@/dashboards/search"
import { couldNotLoad } from "@/lib/copy"
import { offsetPageState, pagingOf, pagingSearch } from "@/lib/paging"
import { actingLine } from "@/lib/author"
import { RelativeTime } from "@/components/relative-time"
import { cn } from "@/lib/utils"
import { dashboardLink, runLink } from "@/lib/links"

import { RestoreVersionButton } from "./restore-version-button"
import type { HistorySearch } from "./search"
import { versionPageQuery, type VersionMeta } from "./use-version-history"

type Props = {
  dashboardId: string
  latestVersion: number
  back: string | undefined
  search: HistorySearch
  onCompare: (version: number) => void
  onRestored: () => void
}

function Author({ meta }: { meta: VersionMeta }) {
  if (meta.agent_request_id === null) {
    return (
      <BylineName name={meta.actor.label} acting={actingLine(meta.actor)} />
    )
  }
  return (
    <span className="inline-flex flex-wrap items-center gap-x-1.5 gap-y-0.5">
      <AuthorMark mark={markOf(meta.actor)} size={20} />
      <BylineName name={meta.actor.label} acting={actingLine(meta.actor)} />
      <Link
        {...runLink(meta.agent_request_id)}
        aria-label={`From chat for version ${meta.version}`}
        className="rounded-sm font-medium underline-offset-2 outline-none hover:underline focus-visible:ring-2 focus-visible:ring-ring"
      >
        From chat
      </Link>
    </span>
  )
}

type Row = { kind: "version"; id: string; meta: VersionMeta } | SkeletonRow

function versionColumns({
  dashboardId,
  latestVersion,
  back,
  onCompare,
  onRestored,
}: Omit<Props, "search">): DataGridColumn<Row>[] {
  return [
    {
      id: "version",
      header: "Version",
      width: 170,
      autoHeight: true,
      cell: dataCell<Row, "version">("version", "h-5 w-10", ({ meta }) => (
        <div className="flex flex-wrap items-center gap-1.5">
          <span className="font-medium tabular-nums">v{meta.version}</span>
          {meta.version === latestVersion ? (
            <Badge variant="muted">Latest</Badge>
          ) : null}
          {meta.restored_from !== null ? (
            <Badge variant="outline">Restored from v{meta.restored_from}</Badge>
          ) : null}
        </div>
      )),
    },
    {
      id: "summary",
      header: "Summary",
      minWidth: 240,
      flex: 2,
      autoHeight: true,
      cell: dataCell<Row, "version">(
        "version",
        "h-5 w-40 max-w-full",
        ({ meta }) =>
          meta.summary === "" ? (
            <span className="text-muted-foreground">No summary</span>
          ) : (
            <span className="wrap-anywhere">{meta.summary}</span>
          )
      ),
    },
    {
      id: "author",
      header: "Author",
      minWidth: 160,
      flex: 1,
      autoHeight: true,
      cell: dataCell<Row, "version">("version", "h-5 w-20", ({ meta }) => (
        <span className="wrap-anywhere">
          <Author meta={meta} />
        </span>
      )),
    },
    {
      id: "saved",
      header: "Saved",
      width: 110,
      cell: dataCell<Row, "version">("version", "h-5 w-16", ({ meta }) => (
        <span className="text-muted-foreground">
          <RelativeTime iso={meta.created_at} />
        </span>
      )),
    },
    {
      id: "actions",
      header: "Actions",
      width: 240,
      action: true,
      cell: dataCell<Row, "version">("version", "h-7 w-32", ({ meta }) => {
        const latest = meta.version === latestVersion
        return (
          <div className="flex flex-wrap items-center gap-1.5 sm:flex-nowrap">
            <Link
              {...dashboardLink(dashboardId)}
              search={
                latest
                  ? dashboardSearchFromBack(back, { dropVersion: true })
                  : {
                      ...dashboardSearchFromBack(back, { dropVersion: true }),
                      version: meta.version,
                    }
              }
              aria-label={`View version ${meta.version}`}
              className={cn(buttonVariants({ variant: "outline", size: "sm" }))}
            >
              View
            </Link>
            <Button
              variant="outline"
              size="sm"
              aria-label={`Compare version ${meta.version} with ${
                meta.version === 1
                  ? "an empty dashboard"
                  : `version ${meta.version - 1}`
              }`}
              onClick={() => onCompare(meta.version)}
            >
              Compare
            </Button>
            {latest ? null : (
              <RestoreVersionButton
                dashboardId={dashboardId}
                version={meta.version}
                latestVersion={latestVersion}
                onRestored={onRestored}
              />
            )}
          </div>
        )
      }),
    },
  ]
}

const rowId = (row: Row) => row.id
const skeleton = skeletonRows(5)

export function VersionList({
  dashboardId,
  latestVersion,
  back,
  search,
  onCompare,
  onRestored,
}: Props) {
  const { page, pageSize: size } = pagingOf(search)
  const query = useQuery(versionPageQuery(dashboardId, page, size))
  const rows = useMemo<Row[]>(
    () =>
      query.data?.versions.map((meta) => ({
        kind: "version",
        id: String(meta.version),
        meta,
      })) ?? [],
    [query.data]
  )
  const columns = useMemo(
    () =>
      versionColumns({
        dashboardId,
        latestVersion,
        back,
        onCompare,
        onRestored,
      }),
    [dashboardId, latestVersion, back, onCompare, onRestored]
  )

  return (
    <section aria-label="Versions">
      {query.isError ? (
        <Alert variant="destructive" className="mb-4">
          <AlertTitle>{couldNotLoad("versions")}</AlertTitle>
          <AlertDescription>
            <p>{query.error.message}</p>
            <Button
              variant="outline"
              size="sm"
              className="text-foreground"
              disabled={query.isFetching}
              focusableWhenDisabled
              aria-busy={query.isFetching}
              onClick={() => void query.refetch()}
            >
              Retry
            </Button>
          </AlertDescription>
        </Alert>
      ) : null}
      {query.isError && !query.data ? null : (
        <DataGrid
          label="Versions"
          busy={query.isPending}
          rows={query.isPending ? skeleton : rows}
          columns={columns}
          rowId={rowId}
          {...(query.data === undefined
            ? {}
            : {
                pager: (
                  <Pager
                    state={offsetPageState({
                      page,
                      pageSize: size,
                      total: query.data.total_count,
                    })}
                    noun="versions"
                    qualifier=""
                    busy={query.isFetching}
                    navigation={{
                      kind: "links",
                      search: (nextPage, nextSize) => ({
                        ...(search.from === undefined
                          ? {}
                          : { from: search.from }),
                        ...(search.to === undefined ? {} : { to: search.to }),
                        ...(search.back === undefined
                          ? {}
                          : { back: search.back }),
                        ...pagingSearch(nextPage, nextSize),
                      }),
                    }}
                  />
                ),
              })}
        />
      )}
    </section>
  )
}
