import { useRef, useState } from "react"
import { useQuery } from "@tanstack/react-query"
import { Link } from "@tanstack/react-router"

import { loadProblemText } from "@/api/errors"
import { DataGrid, type DataGridColumn } from "@/components/data-grid/data-grid"
import { TruncatedText } from "@/components/data-grid/truncated-text"
import { EmptyState } from "@/components/empty-state"
import { FilterToolbar } from "@/components/filter-toolbar"
import { LoadProblem } from "@/components/load-problem"
import { PageHeader } from "@/components/page-header"
import { Pager } from "@/components/pager"
import { RelativeTime } from "@/components/relative-time"
import { StatusLabel } from "@/components/status-label"
import { Button, buttonVariants } from "@/components/ui/button"
import { Skeleton } from "@/components/ui/skeleton"
import { Tabs, TabsList, TabsTrigger } from "@/components/ui/tabs"
import { couldNotLoad } from "@/lib/copy"
import { offsetPageState, pagingOf, pagingSearch } from "@/lib/paging"
import { cn } from "@/lib/utils"

import { AlertService } from "./alert-service"
import { AlertSetupPanel } from "./alert-setup-panel"
import {
  alertStatus,
  emptyTitles,
  isStateFilter,
  stateFilters,
  type Alert,
  type AlertsSearch,
} from "./alert-view"
import { alertsPageQuery } from "./queries"

type Props = {
  search: AlertsSearch
  onSearch: (next: AlertsSearch) => void
}

export function AlertList({ search, onSearch }: Props) {
  const { state = "firing" } = search
  const { page, pageSize } = pagingOf(search)
  const list = useQuery(alertsPageQuery(state, page, pageSize))
  const setupButton = useRef<HTMLButtonElement>(null)
  const [settingUp, setSettingUp] = useState(false)
  return (
    <>
      <PageHeader
        title="Alerts"
        actions={
          <>
            <Link
              to="/alerts/rules"
              className={cn(buttonVariants({ variant: "outline" }))}
            >
              Alert rules
            </Link>
            <Button
              ref={setupButton}
              variant="outline"
              onClick={() => setSettingUp(true)}
            >
              Connect Alertmanager
            </Button>
          </>
        }
      />
      <FilterToolbar label="Alert filters">
        <Tabs
          value={state}
          onValueChange={(next) => {
            if (!isStateFilter(next)) return
            onSearch({
              state: next === "firing" ? undefined : next,
              page_size: search.page_size,
            })
          }}
        >
          <TabsList aria-label="State">
            {stateFilters.map((filter) => (
              <TabsTrigger key={filter.value} value={filter.value}>
                {filter.label}
              </TabsTrigger>
            ))}
          </TabsList>
        </Tabs>
      </FilterToolbar>
      {list.data === undefined ? (
        list.isError ? (
          <LoadProblem
            title={couldNotLoad("alerts")}
            detail={loadProblemText(list.error)}
            retrying={list.isFetching}
            onRetry={() => void list.refetch()}
          />
        ) : (
          <Skeleton aria-busy="true" className="h-28 rounded-card" />
        )
      ) : list.data.total_count === 0 ? (
        <EmptyState framed title={emptyTitles[state]}>
          Alerts that Alertmanager sends or an alert rule opens show up here,
          and a custom agent can start work on them.
        </EmptyState>
      ) : (
        <DataGrid
          label="Alerts"
          rows={list.data.alerts}
          columns={columns}
          rowId={(alert) => alert.id}
          pager={
            <Pager
              state={offsetPageState({
                page,
                pageSize,
                total: list.data.total_count,
              })}
              noun="alerts"
              qualifier=""
              busy={list.isFetching}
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
      {settingUp ? (
        <AlertSetupPanel
          trigger={setupButton}
          onClose={() => setSettingUp(false)}
        />
      ) : null}
    </>
  )
}

const columns: DataGridColumn<Alert>[] = [
  {
    id: "title",
    header: "Alert",
    minWidth: 240,
    flex: 3,
    autoHeight: true,
    cell: (alert) => (
      <span className="flex min-w-0 flex-col gap-0.5 py-2">
        <Link
          to="/alerts/$alertId"
          params={{ alertId: alert.id }}
          className="font-medium wrap-anywhere underline-offset-4 hover:underline"
        >
          {alert.title}
        </Link>
        {alert.summary === "" || alert.summary === alert.title ? null : (
          <TruncatedText lines={2}>
            <span className="text-muted-foreground">{alert.summary}</span>
          </TruncatedText>
        )}
      </span>
    ),
  },
  {
    id: "state",
    header: "State",
    width: 160,
    status: true,
    cell: (alert) => {
      const status = alertStatus(alert)
      return <StatusLabel tone={status.tone}>{status.label}</StatusLabel>
    },
  },
  {
    id: "severity",
    header: "Severity",
    width: 120,
    cell: (alert) => alert.severity ?? "",
  },
  {
    id: "service",
    header: "Service",
    minWidth: 140,
    flex: 1,
    cell: (alert) =>
      alert.service === null ? "" : <AlertService name={alert.service} />,
  },
  {
    id: "fired",
    header: "Fired",
    width: 110,
    cell: (alert) => (
      <span className="whitespace-nowrap text-muted-foreground">
        <RelativeTime iso={alert.started_at} />
      </span>
    ),
  },
  {
    id: "count",
    header: "Times fired",
    width: 110,
    align: "right",
    cell: (alert) => alert.count,
  },
]
