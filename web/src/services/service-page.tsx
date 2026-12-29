import { useId, useMemo, useRef, useState, type ReactNode } from "react"
import { Link, useNavigate, useRouteContext } from "@tanstack/react-router"
import { useQuery, useQueryClient } from "@tanstack/react-query"
import { PencilIcon, Trash2Icon } from "lucide-react"

import { ApiError, loadProblemText } from "@/api/errors"
import { serviceKeys } from "@/api/keys"
import { DataGrid, type DataGridColumn } from "@/components/data-grid/data-grid"
import { LoadProblem } from "@/components/load-problem"
import { MoreActions } from "@/components/more-actions"
import { PageHeader } from "@/components/page-header"
import { Pager } from "@/components/pager"
import { RelativeTime } from "@/components/relative-time"
import { Button, buttonVariants } from "@/components/ui/button"
import { DropdownMenuItem } from "@/components/ui/dropdown-menu"
import { Skeleton } from "@/components/ui/skeleton"
import { useButtonPaging } from "@/components/use-button-paging"
import { useDatasourceName } from "@/datasources/queries"
import { couldNotLoad } from "@/lib/copy"
import { useDocumentTitle } from "@/lib/document-title"
import { offsetPageState, pageOffset } from "@/lib/paging"
import { roleAtLeast } from "@/lib/roles"
import { cn } from "@/lib/utils"
import { TopRowTitle, topRowTitleClass } from "@/shell/top-row-title"

import { DeleteServiceDialog } from "./delete-service-dialog"
import { OwnerLink } from "./owner-link"
import {
  serviceQuery,
  type ServiceDetail,
  type ServiceNeighbour,
  type ServiceSource,
} from "./queries"
import { ServiceDialog } from "./service-dialog"
import { ServiceLinks } from "./service-links"

const signalText: Record<ServiceSource["signal"], string> = {
  logs: "Logs",
  traces: "Traces",
  metrics: "Metrics",
}

export function ServicePage({ serviceId }: { serviceId: string }) {
  const query = useQuery(serviceQuery(serviceId))
  const service = query.data
  const name = service?.name ?? "Service"
  useDocumentTitle(`${name} - Observebase`)
  if (service !== undefined) return <LoadedService service={service} />
  return (
    <>
      <TopRowTitle>
        <span aria-current="page" className={topRowTitleClass}>
          {name}
        </span>
      </TopRowTitle>
      {!query.isError ? (
        <Skeleton aria-busy="true" className="h-28 rounded-card" />
      ) : isMissing(query.error) ? (
        <ServiceNotFound />
      ) : (
        <LoadProblem
          title={couldNotLoad("this service")}
          detail={loadProblemText(query.error)}
          retrying={query.isFetching}
          onRetry={() => void query.refetch()}
        />
      )}
    </>
  )
}

function isMissing(error: unknown): boolean {
  return (
    error instanceof ApiError && (error.status === 404 || error.status === 400)
  )
}

function ServiceNotFound() {
  return (
    <div className="flex flex-col items-center justify-center gap-4 p-6 text-center">
      <h1 className="text-2xl font-semibold">Service not found</h1>
      <p className="text-sm text-muted-foreground">
        It may have been deleted, or you do not have access.
      </p>
      <Link
        to="/services"
        className={cn(buttonVariants({ variant: "outline" }))}
      >
        Back to services
      </Link>
    </div>
  )
}

function LoadedService({ service }: { service: ServiceDetail }) {
  const { principal } = useRouteContext({ from: "/_authed" })
  const navigate = useNavigate()
  const queryClient = useQueryClient()
  const datasourceName = useDatasourceName()
  const editButton = useRef<HTMLButtonElement>(null)
  const moreButton = useRef<HTMLButtonElement>(null)
  const [dialog, setDialog] = useState<"edit" | "delete" | null>(null)
  const neighbours = useMemo(
    () => neighbourColumns(datasourceName),
    [datasourceName]
  )
  const sources = useMemo(() => sourceColumns(datasourceName), [datasourceName])
  return (
    <>
      <PageHeader
        title={service.name}
        actions={
          roleAtLeast(principal.role, "editor") ? (
            <>
              <Button
                ref={editButton}
                variant="outline"
                onClick={() => setDialog("edit")}
              >
                <PencilIcon aria-hidden="true" />
                Edit
              </Button>
              <MoreActions ref={moreButton}>
                <DropdownMenuItem
                  variant="destructive"
                  onClick={() => setDialog("delete")}
                >
                  <Trash2Icon aria-hidden="true" />
                  Delete service
                </DropdownMenuItem>
              </MoreActions>
            </>
          ) : null
        }
      />
      <dl className="mb-6 flex flex-wrap gap-x-10 gap-y-3 text-13">
        <Fact label="Owner">
          <OwnerLink owner={service.owner} />
        </Fact>
        <Fact label="Last seen">
          {service.last_seen_at === null ? (
            <span className="text-muted-foreground">Not seen yet</span>
          ) : (
            <RelativeTime iso={service.last_seen_at} />
          )}
        </Fact>
        <Fact label="Links">
          <ServiceLinks links={service.links} />
        </Fact>
      </dl>
      <div className="flex flex-col gap-6">
        <Section
          title="Calls"
          empty="No calls to other services seen."
          rows={service.calls}
          columns={neighbours}
          rowId={neighbourRowId}
          noun="services"
        />
        <Section
          title="Called by"
          empty="No calls from other services seen."
          rows={service.called_by}
          columns={neighbours}
          rowId={neighbourRowId}
          noun="services"
        />
        {service.truncated ? (
          <p className="text-xs text-muted-foreground">
            Only the calls seen most recently are listed.
          </p>
        ) : null}
        <Section
          title="Seen in"
          empty="Not seen in a datasource you can read."
          rows={service.sources}
          columns={sources}
          rowId={sourceRowId}
          noun="datasources"
        />
      </div>
      {dialog === "edit" ? (
        <ServiceDialog
          service={service}
          onClose={() => setDialog(null)}
          onSaved={() => undefined}
          finalFocus={editButton}
        />
      ) : null}
      {dialog === "delete" ? (
        <DeleteServiceDialog
          service={service}
          onClose={() => setDialog(null)}
          onDeleted={() =>
            void navigate({ to: "/services" }).then(() =>
              queryClient.removeQueries({
                queryKey: serviceKeys.detail(service.id),
              })
            )
          }
          finalFocus={moreButton}
        />
      ) : null}
    </>
  )
}

function Fact({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="flex min-w-0 flex-col gap-1">
      <dt className="text-xs text-muted-foreground">{label}</dt>
      <dd className="m-0 min-w-0">{children}</dd>
    </div>
  )
}

function Section<T>({
  title,
  empty,
  rows,
  columns,
  rowId,
  noun,
}: {
  title: string
  empty: string
  rows: readonly T[]
  columns: readonly DataGridColumn<T>[]
  rowId: (row: T) => string
  noun: string
}) {
  const headingId = useId()
  const { page, pageSize, navigation } = useButtonPaging()
  const start = pageOffset(page, pageSize)
  return (
    <section aria-labelledby={headingId} className="flex flex-col gap-2">
      <h2 id={headingId} className="text-sm font-semibold">
        {title}
      </h2>
      {rows.length === 0 ? (
        <p className="text-13 text-muted-foreground">{empty}</p>
      ) : (
        <DataGrid
          labelledBy={headingId}
          rows={rows.slice(start, start + pageSize)}
          columns={columns}
          rowId={rowId}
          pager={
            <Pager
              state={offsetPageState({ page, pageSize, total: rows.length })}
              noun={noun}
              qualifier=""
              navigation={navigation}
            />
          }
        />
      )}
    </section>
  )
}

function neighbourRowId(neighbour: ServiceNeighbour): string {
  return neighbour.id
}

function sourceRowId(source: ServiceSource): string {
  return `${source.datasource_uid}:${source.signal}`
}

type Seen = { first_seen_at: string; last_seen_at: string }

function seenColumns<T extends Seen>(): DataGridColumn<T>[] {
  return [
    {
      id: "first-seen",
      header: "First seen",
      width: 120,
      cell: (row) => <RelativeTime iso={row.first_seen_at} />,
    },
    {
      id: "last-seen",
      header: "Last seen",
      width: 120,
      cell: (row) => <RelativeTime iso={row.last_seen_at} />,
    },
  ]
}

function neighbourColumns(
  datasourceName: (uid: string) => string
): DataGridColumn<ServiceNeighbour>[] {
  return [
    {
      id: "service",
      header: "Service",
      minWidth: 180,
      flex: 2,
      cell: (neighbour) => (
        <Link
          to="/services/$serviceId"
          params={{ serviceId: neighbour.id }}
          title={neighbour.name}
          className="block min-w-0 truncate font-medium hover:underline"
        >
          {neighbour.name}
        </Link>
      ),
    },
    {
      id: "owner",
      header: "Owner",
      minWidth: 140,
      flex: 1,
      cell: (neighbour) => <OwnerLink owner={neighbour.owner} />,
    },
    {
      id: "datasources",
      header: "Datasource",
      minWidth: 140,
      flex: 1,
      cell: (neighbour) =>
        neighbour.datasource_uids.map(datasourceName).join(", "),
    },
    ...seenColumns<ServiceNeighbour>(),
  ]
}

function sourceColumns(
  datasourceName: (uid: string) => string
): DataGridColumn<ServiceSource>[] {
  return [
    {
      id: "datasource",
      header: "Datasource",
      minWidth: 180,
      flex: 2,
      cell: (source) => datasourceName(source.datasource_uid),
    },
    {
      id: "signal",
      header: "Signal",
      minWidth: 140,
      flex: 1,
      cell: (source) => signalText[source.signal],
    },
    ...seenColumns<ServiceSource>(),
  ]
}
