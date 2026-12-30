import { useState } from "react"
import { Link, useRouteContext } from "@tanstack/react-router"
import { TextSearchIcon } from "lucide-react"

import { MoreActions } from "@/components/more-actions"
import { PageHeader } from "@/components/page-header"
import { Alert, AlertDescription } from "@/components/ui/alert"
import { DropdownMenuItem } from "@/components/ui/dropdown-menu"
import { TimeRangeControl } from "@/dashboards/time-range-picker"
import { quickRanges } from "@/lib/time"
import { cn } from "@/lib/utils"

import { AuditDetail } from "./audit-detail"
import { ExportItems, ExportNotice, useAuditExport } from "./audit-export"
import { AuditFacets } from "./audit-facets"
import { AuditFilterBar } from "./audit-filter-bar"
import { AuditHistogram } from "./audit-histogram"
import { auditInLogsLink } from "./open-in-logs"
import { queryProblemOf } from "./query-problem"
import { defaultFrom, defaultTo, followsNow, type AuditView } from "./search"
import { AuditResults, useShownEvents } from "./audit-results"
import { LiveTail, useLiveFollow } from "./live-follow"
import { useAuditSearch } from "./use-audit-search"

const auditRanges = [
  ...quickRanges,
  { label: "Last 90 days", from: "now-90d", to: "now" },
  { label: "Last 365 days", from: "now-365d", to: "now" },
]

export function AuditLog({
  view,
  onView,
}: {
  view: AuditView
  onView: (next: AuditView) => void
}) {
  const { principal } = useRouteContext({ from: "/_authed" })
  const [liveNotice, setLiveNotice] = useState<string | null>(null)
  const asked = useAuditSearch({
    view,
    onView,
    onApplied: () => setLiveNotice(null),
  })
  const { applied, shownView, window, search } = asked
  const { events, loadedIds, freshLive, shown, neighbors } = useShownEvents(
    window,
    view,
    asked.liveRows
  )
  const onFirstPage = view.page === 1
  const endsNow = followsNow(shownView) && window !== null
  const live = useLiveFollow({
    q: applied.q,
    canFollow: endsNow && onFirstPage,
    onFirstPage,
    failed: events.isError,
    onEvent: (event) => asked.addLiveEvent(event, loadedIds),
    refresh: asked.refresh,
    onNotice: setLiveNotice,
  })
  const exporter = useAuditExport(window)
  const problem = queryProblemOf(events.error, applied.q)
  const searchRange = (range: { from: string; to: string }) =>
    search({ ...shownView, ...range, event: null })
  const openEvent = (id: string) => onView({ ...shownView, event: id })

  return (
    <div className="flex flex-col gap-4">
      <PageHeader
        title="Audit log"
        actions={
          <>
            <TimeRangeControl
              value={{ from: applied.from, to: applied.to }}
              onChange={searchRange}
              quickRanges={auditRanges}
            />
            <LiveTail live={live} endsNow={endsNow} onFirstPage={onFirstPage} />
            <MoreActions>
              {principal.role === "auditor" ? null : (
                <DropdownMenuItem
                  className="narrow:min-h-11"
                  render={<Link {...auditInLogsLink(applied)} />}
                >
                  <TextSearchIcon aria-hidden="true" />
                  Open in Logs
                </DropdownMenuItem>
              )}
              <ExportItems
                disabled={
                  window === null || problem !== null || exporter.pending
                }
                onExport={(format) => void exporter.start(format)}
              />
            </MoreActions>
          </>
        }
      />
      <AuditFilterBar
        draft={asked.draft}
        onDraft={asked.setDraft}
        onRun={() => asked.run(asked.draft)}
        problem={asked.rejected ?? problem}
      />
      {liveNotice !== null ? (
        <Alert role="alert">
          <AlertDescription>{liveNotice}</AlertDescription>
        </Alert>
      ) : null}
      {exporter.notice !== null ? (
        <ExportNotice notice={exporter.notice} onDismiss={exporter.dismiss} />
      ) : null}
      {asked.rangeProblem !== undefined ? (
        <Alert variant="destructive" role="alert">
          <AlertDescription>{asked.rangeProblem}</AlertDescription>
        </Alert>
      ) : null}
      <div
        className={cn(
          "flex flex-col gap-4",
          asked.rejected !== null && "opacity-60"
        )}
      >
        {window !== null && problem === null ? (
          <>
            <AuditHistogram
              window={window}
              liveCount={freshLive.length}
              onRange={searchRange}
            />
            <AuditFacets
              window={window}
              query={asked.draft}
              live={freshLive}
              onQuery={asked.run}
            />
            <AuditResults
              events={events}
              shown={shown}
              freshCount={freshLive.length}
              view={view}
              filtered={
                applied.q !== "" ||
                applied.from !== defaultFrom ||
                applied.to !== defaultTo
              }
              onClearFilters={() =>
                search({
                  ...shownView,
                  q: "",
                  from: defaultFrom,
                  to: defaultTo,
                  event: null,
                })
              }
              onSelect={openEvent}
            />
          </>
        ) : null}
      </div>
      {view.event !== null ? (
        <AuditDetail
          id={view.event}
          neighbors={neighbors}
          onSelect={openEvent}
          onQuery={(q) => search({ ...shownView, q })}
          onClose={() => onView({ ...shownView, event: null })}
        />
      ) : null}
    </div>
  )
}
