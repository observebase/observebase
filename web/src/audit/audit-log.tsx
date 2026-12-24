import { useId, useMemo, useRef, useState } from "react"
import { useQuery, useQueryClient } from "@tanstack/react-query"
import { Link, useRouteContext } from "@tanstack/react-router"
import { TextSearchIcon } from "lucide-react"

import { loadProblemText } from "@/api/errors"
import type { AuditWindowKey } from "@/api/keys"
import { EmptyState } from "@/components/empty-state"
import { PageHeader } from "@/components/page-header"
import { Pager } from "@/components/pager"
import { Alert, AlertDescription } from "@/components/ui/alert"
import { Button, buttonVariants } from "@/components/ui/button"
import { Label } from "@/components/ui/label"
import { Skeleton } from "@/components/ui/skeleton"
import { Switch } from "@/components/ui/switch"
import { TimeRangeControl } from "@/dashboards/time-range-picker"
import { couldNotLoad } from "@/lib/copy"
import { offsetPageState } from "@/lib/paging"
import { quickRanges } from "@/lib/time"
import { cn } from "@/lib/utils"
import { SettingsProblem } from "@/settings/settings-card"

import { AuditDetail } from "./audit-detail"
import { ExportMenu, ExportNotice, useAuditExport } from "./audit-export"
import { AuditFacets } from "./audit-facets"
import { AuditFilterBar } from "./audit-filter-bar"
import { AuditHistogram } from "./audit-histogram"
import { AuditTable } from "./audit-table"
import { auditInLogsLink } from "./open-in-logs"
import { eventCountText } from "./histogram"
import { auditEventsQuery } from "./queries"
import {
  appliedKey,
  appliedOf,
  frameOf,
  needsCheck,
  syncFrame,
  type Frame,
} from "./frame"
import { AuditQueryError, queryProblemOf, rejectionOf } from "./query-problem"
import {
  auditSearchOf,
  auditWindow,
  defaultFrom,
  defaultTo,
  followsNow,
  sameSearchLater,
  type AuditView,
} from "./search"
import { neighborsOf } from "./step"
import { withLiveEvent } from "./stream"
import { useAuditStream } from "./use-audit-stream"

const auditRanges = [
  ...quickRanges,
  { label: "Last 90 days", from: "now-90d", to: "now" },
  { label: "Last 365 days", from: "now-365d", to: "now" },
]

const leftLiveText =
  "Live stopped because you left the first page. Go back to page 1 and turn it on again."

const restartedText =
  "Live follow restarted: the stream could not resume from the last event it showed, so the list was reloaded up to now."

type Rejection = { q: string; key: string; error: AuditQueryError }

function liveStatus(state: {
  endsNow: boolean
  onFirstPage: boolean
  following: boolean
  connected: boolean
}): string | null {
  if (!state.endsNow) return "Needs a range ending now"
  if (!state.onFirstPage) return "First page only"
  return state.following && !state.connected ? "Connecting..." : null
}

function stamp(): number {
  return Date.now()
}

const emptyWindow: AuditWindowKey = { q: "", since: "", until: "" }

export function AuditLog({
  view,
  onView,
}: {
  view: AuditView
  onView: (next: AuditView) => void
}) {
  const { principal } = useRouteContext({ from: "/_authed" })
  const urlKey = appliedKey(appliedOf(view))
  const [frame, setFrame] = useState<Frame>(() =>
    frameOf(appliedOf(view), urlKey, stamp())
  )
  if (frame.seen !== urlKey) {
    setFrame((current) => syncFrame(current, view, stamp()))
  }
  const { applied, anchor } = frame
  const shownView: AuditView = {
    ...applied,
    event: view.event,
    page: view.page,
    size: view.size,
  }
  const queryClient = useQueryClient()
  const [rejection, setRejection] = useState<Rejection | null>(null)
  const [liveOn, setLiveOn] = useState(false)
  const [liveNotice, setLiveNotice] = useState<string | null>(null)

  const refresh = () =>
    setFrame((current) => frameOf(current.applied, current.seen, stamp()))

  function apply(next: AuditView, at: number) {
    setLiveNotice(null)
    setFrame((current) => frameOf(appliedOf(next), current.seen, at))
    onView({ ...next, page: 1 })
  }

  const resolved = useMemo(
    () => auditWindow(applied.from, applied.to, anchor),
    [applied.from, applied.to, anchor]
  )
  const window: AuditWindowKey | null =
    resolved.problem === undefined
      ? { q: applied.q, since: resolved.since, until: resolved.until }
      : null

  const latestCheck = useRef(0)

  function search(next: AuditView) {
    latestCheck.current += 1
    setRejection(null)
    if (needsCheck(applied, next) && resolved.problem === undefined) {
      void check(next, latestCheck.current)
      setDraft({ applied: applied.q, text: next.q })
      return
    }
    apply(next, stamp())
  }

  async function check(next: AuditView, ticket: number) {
    const anchor = stamp()
    const range = auditWindow(next.from, next.to, anchor)
    if (range.problem !== undefined) {
      apply(next, anchor)
      return
    }
    const outcome = await queryClient
      .query(
        auditEventsQuery(
          { q: next.q, since: range.since, until: range.until },
          1,
          next.size
        )
      )
      .then(() => null)
      .catch((error: unknown) => error)
    if (ticket !== latestCheck.current) return
    if (outcome instanceof AuditQueryError) {
      setRejection({
        q: next.q,
        key: appliedKey(applied),
        error: outcome,
      })
      return
    }
    apply(next, anchor)
  }

  const [draft, setDraft] = useState({ applied: applied.q, text: applied.q })
  if (draft.applied !== applied.q) {
    setDraft({ applied: applied.q, text: applied.q })
  }

  const liveRows = frame.live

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

  const onFirstPage = view.page === 1
  const canFollow = followsNow(shownView) && window !== null && onFirstPage
  if (liveOn && !onFirstPage) {
    setLiveOn(false)
    setLiveNotice(leftLiveText)
  }
  const following = liveOn && canFollow && !events.isError
  const stream = useAuditStream({
    q: applied.q,
    enabled: following,
    onEvent: (event) => {
      const now = stamp()
      setFrame((current) => ({
        ...current,
        ...withLiveEvent(current, event, loadedIds, now),
      }))
    },
    onRestart: () => {
      refresh()
      setLiveNotice(restartedText)
    },
    onStop: (message) => {
      setLiveOn(false)
      setLiveNotice(message)
    },
  })

  const exporter = useAuditExport(window)
  const liveId = useId()
  const problem = queryProblemOf(events.error, applied.q)
  const filtered =
    applied.q !== "" || applied.from !== defaultFrom || applied.to !== defaultTo
  const activeRejection =
    rejection !== null &&
    rejection.key === appliedKey(applied) &&
    rejection.q === draft.text
      ? rejection
      : null
  const barProblem =
    activeRejection === null
      ? problem
      : rejectionOf(activeRejection.error, activeRejection.q)

  function run(raw: string) {
    const q = raw.trimEnd()
    setDraft({ applied: applied.q, text: q })
    search({ ...shownView, q, event: null })
  }

  return (
    <div className="flex flex-col gap-4">
      <PageHeader
        title="Audit log"
        actions={
          <>
            <TimeRangeControl
              value={{ from: applied.from, to: applied.to }}
              onChange={(range) =>
                search({ ...shownView, ...range, event: null })
              }
              quickRanges={auditRanges}
            />
            {principal.role === "auditor" ? null : (
              <Link
                {...auditInLogsLink(applied)}
                title="Open the same events in the log explorer"
                className={cn(buttonVariants({ variant: "outline" }))}
              >
                <TextSearchIcon aria-hidden="true" />
                Open in Logs
              </Link>
            )}
            <ExportMenu
              disabled={window === null || problem !== null}
              pending={exporter.pending}
              onExport={(format) => void exporter.start(format)}
            />
          </>
        }
      />
      <AuditFilterBar
        draft={draft.text}
        onDraft={(text) => setDraft({ applied: applied.q, text })}
        onRun={() => run(draft.text)}
        problem={barProblem}
      />
      <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
        <div className="flex items-center gap-2">
          <Switch
            id={liveId}
            checked={liveOn && canFollow}
            disabled={!canFollow}
            aria-describedby={`${liveId}-hint`}
            onCheckedChange={(next) => {
              if (next) refresh()
              setLiveOn(next)
              setLiveNotice(null)
            }}
          />
          <Label htmlFor={liveId}>Live</Label>
        </div>
        <p
          id={`${liveId}-hint`}
          role="status"
          className="text-xs text-muted-foreground"
        >
          {liveStatus({
            endsNow: followsNow(shownView) && window !== null,
            onFirstPage,
            following,
            connected: stream.connected,
          })}
        </p>
      </div>
      {liveNotice !== null ? (
        <Alert role="alert">
          <AlertDescription>{liveNotice}</AlertDescription>
        </Alert>
      ) : null}
      {exporter.notice !== null ? (
        <ExportNotice notice={exporter.notice} onDismiss={exporter.dismiss} />
      ) : null}
      {resolved.problem !== undefined ? (
        <Alert variant="destructive" role="alert">
          <AlertDescription>{resolved.problem}</AlertDescription>
        </Alert>
      ) : null}
      <div
        className={cn(
          "flex flex-col gap-4",
          activeRejection !== null && "opacity-60"
        )}
      >
        {window !== null && problem === null ? (
          <>
            <AuditHistogram
              window={window}
              liveCount={freshLive.length}
              onRange={(range) =>
                search({ ...shownView, ...range, event: null })
              }
            />
            <AuditFacets
              window={window}
              query={draft.text}
              live={freshLive}
              onQuery={run}
            />
          </>
        ) : null}
        {window === null || problem !== null ? null : events.isError &&
          events.data === undefined ? (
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
        ) : events.data === undefined ? (
          <div className="flex flex-col gap-3 rounded-card border p-4">
            <Skeleton className="h-5 w-full" />
            <Skeleton className="h-5 w-5/6" />
            <Skeleton className="h-5 w-2/3" />
          </div>
        ) : shown.length === 0 && onFirstPage ? (
          filtered ? (
            <EmptyState
              framed
              title="No audit events match these filters."
              action={
                <Button
                  variant="outline"
                  size="sm"
                  onClick={() =>
                    search({
                      ...shownView,
                      q: "",
                      from: defaultFrom,
                      to: defaultTo,
                      event: null,
                    })
                  }
                >
                  Clear filters
                </Button>
              }
            />
          ) : (
            <EmptyState framed title="No audit events in the last 24 hours." />
          )
        ) : (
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
                  {...(onFirstPage && freshLive.length > 0
                    ? {
                        note: `${eventCountText(freshLive.length)} new, shown above and not counted in the pages.`,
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
              onSelect={(id) => onView({ ...shownView, event: id })}
            />
          </div>
        )}
      </div>
      {view.event !== null ? (
        <AuditDetail
          id={view.event}
          neighbors={neighbors}
          onSelect={(id) => onView({ ...shownView, event: id })}
          onQuery={(q) => search({ ...shownView, q })}
          onClose={() => onView({ ...shownView, event: null })}
        />
      ) : null}
    </div>
  )
}
