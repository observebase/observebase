import { useMemo } from "react"
import { useQuery } from "@tanstack/react-query"

import { loadProblemText } from "@/api/errors"
import type { AuditWindowKey } from "@/api/keys"
import { EmptyState } from "@/components/empty-state"
import { Pager } from "@/components/pager"
import { Button } from "@/components/ui/button"
import { Skeleton } from "@/components/ui/skeleton"
import { couldNotLoad } from "@/lib/copy"
import { offsetPageState } from "@/lib/paging"
import { SettingsProblem } from "@/settings/settings-card"

import { AuditTable } from "./audit-table"
import { eventCountText } from "./histogram"
import { auditEventsQuery } from "./queries"
import { AuditQueryError } from "./query-problem"
import { auditSearchOf, sameSearchLater, type AuditView } from "./search"
import { neighborsOf } from "./step"
import type { AuditEvent } from "./stream"

const emptyWindow: AuditWindowKey = { q: "", since: "", until: "" }

export function useShownEvents(
  window: AuditWindowKey | null,
  view: AuditView,
  liveRows: readonly AuditEvent[]
) {
  const events = useQuery({
    ...auditEventsQuery(window ?? emptyWindow, view.page, view.size),
    enabled: window !== null,
    placeholderData: (previous, previousQuery) => {
      const before = previousQuery?.queryKey[2]
      return window !== null &&
        before !== undefined &&
        sameSearchLater(before, window)
        ? previous
        : undefined
    },
  })
  const loaded = useMemo(() => events.data?.events ?? [], [events.data])
  const loadedIds = useMemo(
    () => new Set(loaded.map((event) => event.id)),
    [loaded]
  )
  const freshLive = useMemo(
    () => liveRows.filter((event) => !loadedIds.has(event.id)),
    [liveRows, loadedIds]
  )
  const shown = useMemo(
    () => (view.page === 1 ? [...freshLive, ...loaded] : loaded),
    [view.page, freshLive, loaded]
  )

  const neighbors = useMemo(
    () =>
      view.event === null
        ? neighborsOf([], "")
        : neighborsOf(
            shown.map((event) => event.id),
            view.event
          ),
    [shown, view.event]
  )

  return { events, loadedIds, freshLive, shown, neighbors }
}

export function AuditResults({
  events,
  shown,
  freshCount,
  view,
  filtered,
  onClearFilters,
  onSelect,
}: {
  events: ReturnType<typeof useShownEvents>["events"]
  shown: AuditEvent[]
  freshCount: number
  view: AuditView
  filtered: boolean
  onClearFilters: () => void
  onSelect: (id: string) => void
}) {
  if (events.data === undefined) {
    return events.isError ? (
      <SettingsProblem
        title={couldNotLoad("the audit log")}
        detail={
          events.error instanceof AuditQueryError
            ? events.error.message
            : loadProblemText(events.error)
        }
        retrying={events.isFetching}
        onRetry={() => void events.refetch()}
      />
    ) : (
      <div className="flex flex-col gap-3 rounded-card border p-4">
        <Skeleton className="h-5 w-full" />
        <Skeleton className="h-5 w-5/6" />
        <Skeleton className="h-5 w-2/3" />
      </div>
    )
  }
  const onFirstPage = view.page === 1
  if (shown.length === 0 && onFirstPage) {
    return filtered ? (
      <EmptyState
        framed
        title="No audit events match these filters."
        action={
          <Button variant="outline" size="sm" onClick={onClearFilters}>
            Clear filters
          </Button>
        }
      />
    ) : (
      <EmptyState framed title="No audit events in the last 24 hours." />
    )
  }
  return (
    <div className="flex flex-col gap-3">
      <AuditTable
        events={shown}
        selected={view.event}
        panelOpen={view.event !== null}
        pager={
          <Pager
            state={offsetPageState({
              page: view.page,
              pageSize: view.size,
              total: events.data.total_count,
            })}
            noun="audit events"
            qualifier=""
            {...(onFirstPage && freshCount > 0
              ? {
                  note: `${eventCountText(freshCount)} new, shown above and not counted in the pages.`,
                }
              : {})}
            busy={events.isFetching}
            navigation={{
              kind: "links",
              search: (page, size) =>
                auditSearchOf({ ...view, event: null, page, size }),
            }}
          />
        }
        onSelect={onSelect}
      />
    </div>
  )
}
