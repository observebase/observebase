import { Link } from "@tanstack/react-router"
import { useQuery } from "@tanstack/react-query"

import { loadProblemText } from "@/api/errors"
import { DataGrid, type DataGridColumn } from "@/components/data-grid/data-grid"
import { EmptyState } from "@/components/empty-state"
import { FilterToolbar } from "@/components/filter-toolbar"
import { LoadProblem } from "@/components/load-problem"
import { Pager } from "@/components/pager"
import { RelativeTime } from "@/components/relative-time"
import { SearchField } from "@/components/search-field"
import { Badge } from "@/components/ui/badge"
import { Skeleton } from "@/components/ui/skeleton"
import { couldNotLoad } from "@/lib/copy"
import { offsetPageState, pagingOf, pagingSearch } from "@/lib/paging"

import { OwnerLink } from "./owner-link"
import { servicesPageQuery, type Service } from "./queries"
import { ownerParam, type ServicesSearch } from "./search"
import { ServiceLinks } from "./service-links"

type Props = {
  search: ServicesSearch
  onSearch: (next: ServicesSearch) => void
}

function serviceRowId(service: Service): string {
  return service.id
}

const columns: DataGridColumn<Service>[] = [
  {
    id: "name",
    header: "Name",
    minWidth: 200,
    flex: 2,
    cell: (service) => (
      <Link
        to="/services/$serviceId"
        params={{ serviceId: service.id }}
        className="block min-w-0 truncate font-medium hover:underline"
        title={service.name}
      >
        {service.name}
      </Link>
    ),
  },
  {
    id: "owner",
    header: "Owner",
    minWidth: 160,
    flex: 1,
    cell: (service) => <OwnerLink owner={service.owner} />,
  },
  {
    id: "links",
    header: "Links",
    minWidth: 180,
    flex: 1,
    cell: (service) => <ServiceLinks links={service.links} />,
  },
  {
    id: "last-seen",
    header: "Last seen",
    width: 130,
    cell: (service) => <LastSeen iso={service.last_seen_at} />,
  },
]

function LastSeen({ iso }: { iso: string | null }) {
  return iso === null ? (
    <span className="text-muted-foreground">Not seen yet</span>
  ) : (
    <RelativeTime iso={iso} />
  )
}

function ownerNameIn(
  services: readonly Service[] | undefined,
  owner: string | undefined
): string | undefined {
  return services?.find(
    (service) => service.owner !== null && ownerParam(service.owner) === owner
  )?.owner?.name
}

function NoServices({ filtered }: { filtered: boolean }) {
  return filtered ? (
    <EmptyState framed title="No services match these filters." />
  ) : (
    <EmptyState framed title="No services yet.">
      Services appear here within about an hour of sending logs, traces or
      metrics to a connected datasource.
    </EmptyState>
  )
}

export function ServiceList({ search, onSearch }: Props) {
  const { page, pageSize } = pagingOf(search)
  const { q, owner } = search
  const query = useQuery(
    servicesPageQuery(
      {
        ...(q === undefined ? {} : { q }),
        ...(owner === undefined ? {} : { owner }),
      },
      page,
      pageSize
    )
  )
  const filtered = q !== undefined || owner !== undefined
  const listedOwner = ownerNameIn(query.data?.services, owner)
  const owned = useQuery({
    ...servicesPageQuery(owner === undefined ? {} : { owner }, 1, 1),
    enabled:
      owner !== undefined &&
      query.data !== undefined &&
      listedOwner === undefined,
  })
  const ownerName = listedOwner ?? ownerNameIn(owned.data?.services, owner)
  return (
    <>
      <FilterToolbar
        label="Service filters"
        onClear={
          filtered ? () => onSearch({ page_size: search.page_size }) : undefined
        }
      >
        <SearchField
          label="Search services"
          value={q}
          onCommit={(next) =>
            onSearch({ page_size: search.page_size, owner, q: next })
          }
        />
        {owner === undefined ? null : (
          <Badge>Owner: {ownerName ?? "chosen owner"}</Badge>
        )}
      </FilterToolbar>
      {query.data === undefined ? (
        query.isError ? (
          <LoadProblem
            title={couldNotLoad("services")}
            detail={loadProblemText(query.error)}
            retrying={query.isFetching}
            onRetry={() => void query.refetch()}
          />
        ) : (
          <Skeleton aria-busy="true" className="h-28 rounded-card" />
        )
      ) : query.data.total_count === 0 ? (
        <NoServices filtered={filtered} />
      ) : (
        <DataGrid
          label="Services"
          rows={query.data.services}
          columns={columns}
          rowId={serviceRowId}
          pager={
            <Pager
              state={offsetPageState({
                page,
                pageSize,
                total: query.data.total_count,
              })}
              noun="services"
              qualifier=""
              busy={query.isFetching}
              navigation={{
                kind: "links",
                search: (nextPage, nextSize) => ({
                  ...search,
                  ...pagingSearch(nextPage, nextSize),
                }),
              }}
            />
          }
        />
      )}
    </>
  )
}
