import { useEffect, useState, type ReactElement } from "react"
import { useQuery } from "@tanstack/react-query"

import { Pager } from "@/components/pager"
import { EmptyState } from "@/components/empty-state"
import { StatusLabel } from "@/components/status-label"
import { Button } from "@/components/ui/button"
import { Skeleton } from "@/components/ui/skeleton"
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from "@/components/ui/tooltip"
import type { PanelDataResponse } from "@/dashboards/queries"
import type { DatasourceStatus } from "@/datasources/queries"
import {
  defaultPageSize,
  pagesByOffset,
  pageStateOf,
  type PageSize,
} from "@/lib/paging"
import { rangePhrase } from "@/lib/time"
import { useAfterMainQuery } from "@/lib/use-after-main-query"
import { usePageCursors } from "@/lib/use-page-cursors"
import {
  exploreErrorText,
  exploreQuery,
  offlineText,
  shownError,
  waitsOffline,
} from "@/logs/explore"
import { ExploreFailure } from "@/logs/explore-failure"

import { AddToDashboardAction } from "./add-to-dashboard-action"
import { AddToObservationAction } from "./add-to-observation-action"
import { ComparePanel } from "./compare-panel"
import type { Selection } from "./scatter"
import {
  hasTraceStats,
  rangeInFuture,
  searchRange,
  useRangeClock,
  type TraceSearch,
} from "./search"
import {
  attributeFilter,
  keepSelectionSearch,
  traceSearchParams,
  traceSearchParamsWithCursor,
  traceStatsFilter,
} from "./search-query"
import { liveRefreshMs } from "./live-refresh"
import { tracePanelQuery, tracePanelTitle, tracesPanelFor } from "./trace-panel"
import { shorterRange, traceQLProblem } from "./trace-query-problem"
import { durationText, traceRows, type TraceRow } from "./trace-rows"
import {
  histogramPercentile,
  p95Label,
  noTracesText,
  partialNote,
  partialReason,
  traceStatsQuery,
} from "./trace-stats"
import { decodeSort, encodeSort, listOrder } from "./trace-rows"
import { TraceTable, type TraceSortControl } from "./trace-table"

const skeletonRows = [0, 1, 2, 3, 4]

export type UpdateSearch = (
  next: Partial<TraceSearch>,
  options?: { replace?: boolean }
) => void

export function ResultSkeleton() {
  return (
    <div aria-busy="true" className="flex flex-col gap-2">
      {skeletonRows.map((row) => (
        <Skeleton key={row} className="h-8" />
      ))}
    </div>
  )
}

type LoadedPage = { scope: string; data: PanelDataResponse }

type Props = {
  datasource: DatasourceStatus
  search: TraceSearch
  update: UpdateSearch
  live: boolean
}

function useReachablePage({
  scope,
  byOffset,
  requested,
  update,
}: {
  scope: string
  byOffset: boolean
  requested: number
  update: UpdateSearch
}) {
  const cursors = usePageCursors(scope, byOffset)
  const page = cursors.reachable(requested) ? requested : 1
  const [lost, setLost] = useState<{ scope: string; page: number } | null>(null)
  if (page !== requested && lost?.scope !== scope) {
    setLost({ scope, page: requested })
  }

  useEffect(() => {
    if (page !== requested) update({ page: undefined }, { replace: true })
  }, [page, requested, update])

  return {
    page,
    cursor: byOffset ? undefined : cursors.cursorFor(page),
    remember: cursors.remember,
    lostPage: lost?.scope === scope ? lost.page : null,
    forgetLostPage: () => setLost(null),
  }
}

function useTraceRun({ datasource, search, update, live }: Props) {
  const range = searchRange(search)
  const openedAt = useRangeClock(range)
  const polling = {
    refetchInterval: liveRefreshMs(live, range),
    refetchIntervalInBackground: false,
  }
  const pageSize: PageSize = search.page_size ?? defaultPageSize
  const base = traceSearchParams(datasource.type, {
    ...search,
    page: undefined,
  })
  const scope = JSON.stringify([
    datasource.uid,
    base.query,
    base.from,
    base.to,
    pageSize,
    base.sort,
  ])
  const { page, cursor, remember, lostPage, forgetLostPage } = useReachablePage(
    {
      scope,
      byOffset: pagesByOffset(datasource.type),
      requested: search.page ?? 1,
      update,
    }
  )
  const params = traceSearchParamsWithCursor({ ...base, page }, cursor)
  const future = rangeInFuture(range, openedAt)
  const results = useQuery({
    ...exploreQuery(datasource.uid, params),
    ...polling,
    enabled: !future,
  })
  const { ready: statsReady } = useAfterMainQuery(results, scope)
  const stats = useQuery({
    ...traceStatsQuery(datasource.uid, {
      query: traceStatsFilter(datasource.type, search),
      ...range,
    }),
    ...polling,
    enabled: !future && statsReady && hasTraceStats(datasource.type),
  })
  const [lastGood, setLastGood] = useState<LoadedPage | null>(null)
  const fresh =
    results.data !== undefined && !results.isPlaceholderData
      ? results.data
      : undefined
  if (fresh !== undefined && lastGood?.data !== fresh) {
    setLastGood({ scope, data: fresh })
  }
  const nextCursor = fresh?.meta.page?.next
  const freshPage = fresh?.meta.page?.page

  useEffect(() => {
    if (freshPage !== undefined) remember(freshPage, nextCursor)
  }, [freshPage, nextCursor, remember])

  return {
    query: base.query,
    scope,
    page,
    pageSize,
    future,
    results,
    stats,
    data:
      results.data ??
      (results.isError && lastGood?.scope === scope
        ? lastGood.data
        : undefined),
    lostPage,
    forgetLostPage,
  }
}

type TraceRun = ReturnType<typeof useTraceRun>

export function TraceResults(props: Props) {
  const run = useTraceRun(props)
  if (run.future) {
    return (
      <p role="status" className="text-13">
        <StatusLabel tone="warning">
          This time range starts in the future, so no trace can match. Pick an
          earlier range.
        </StatusLabel>
      </p>
    )
  }
  if (waitsOffline(run.results) && !run.data) {
    return <p className="text-13 text-muted-foreground">{offlineText}</p>
  }
  const error = shownError(run.results)
  const failure =
    error === null ? null : (
      <SearchFailure
        text={traceQLProblem(exploreErrorText(error), run.query)}
        onRetry={() => void run.results.refetch()}
        update={props.update}
      />
    )
  if (!run.data) return failure ?? <ResultSkeleton />
  return <LoadedTraces {...props} run={run} data={run.data} failure={failure} />
}

function SearchFailure({
  text,
  onRetry,
  update,
}: {
  text: string
  onRetry: () => void
  update: UpdateSearch
}) {
  const shorter = shorterRange(text)
  return (
    <div className="flex flex-col gap-2">
      <ExploreFailure text={text} onRetry={onRetry} />
      {shorter !== null ? (
        <Button
          type="button"
          variant="outline"
          size="xs"
          className="self-start"
          onClick={() => update({ from: shorter.from, to: "now" })}
        >
          {shorter.label}
        </Button>
      ) : null}
    </div>
  )
}

function LoadedTraces({
  datasource,
  search,
  update,
  run,
  data,
  failure,
}: Props & {
  run: TraceRun
  data: PanelDataResponse
  failure: ReactElement | null
}) {
  const range = searchRange(search)
  const rows = traceRows(data.frames)
  const meta = data.meta
  const state = pageStateOf(
    meta.page,
    rows.length,
    pagesByOffset(datasource.type),
    { page: run.page, pageSize: run.pageSize, truncated: meta.truncated }
  )
  const pager = (
    <Pager
      state={state}
      noun="traces"
      qualifier=" in range"
      busy={run.results.isFetching}
      navigation={{
        kind: "buttons",
        onPage: (next) => {
          run.forgetLostPage()
          update({ page: next })
        },
        onPageSize: (size) =>
          update({ page_size: size === defaultPageSize ? undefined : size }),
      }}
    />
  )
  if (rows.length === 0) {
    return (
      <div className="flex flex-col gap-3">
        {failure}
        <div role={meta.partial ? "status" : undefined}>
          <EmptyState
            framed
            title={noTracesText(
              meta.partial,
              rangePhrase(range.from, range.to)
            )}
          />
        </div>
        {state.hasPrev ? pager : null}
      </div>
    )
  }
  const { stats } = run
  const p95 =
    stats.data === undefined || stats.isError
      ? undefined
      : histogramPercentile(stats.data.histogram, 95)
  const limited = meta.partial || state.hasNext || state.page > 1
  const order = listOrder(
    datasource.type === "clickhouse" ? decodeSort(search.sort) : null
  )
  return (
    <div className="flex flex-col gap-3">
      {failure}
      {run.lostPage !== null ? (
        <p role="status" className="text-13 text-muted-foreground">
          Page {run.lostPage} could not be restored; showing page 1
        </p>
      ) : null}
      {stats.isError ? (
        <p role="status" className="text-13">
          <StatusLabel tone="critical">
            Stats failed:{" "}
            {traceQLProblem(exploreErrorText(stats.error), run.query)}
          </StatusLabel>
        </p>
      ) : null}
      {limited ? (
        <LimitNote
          rows={rows}
          order={order}
          pageSize={run.pageSize}
          hasNext={state.hasNext}
          cut={meta.partial}
          update={update}
        />
      ) : null}
      <SelectableTraceTable
        key={`${run.scope}:${state.page}`}
        datasource={datasource}
        search={search}
        update={update}
        rows={rows}
        p95={p95}
        label={p95Label(search)}
        fitWindow={limited && order.newest}
        pager={pager}
      />
    </div>
  )
}

function LimitNote({
  rows,
  order,
  pageSize,
  hasNext,
  cut,
  update,
}: {
  rows: TraceRow[]
  order: ReturnType<typeof listOrder>
  pageSize: number
  hasNext: boolean
  cut: boolean
  update: UpdateSearch
}) {
  const reason = partialReason({
    order: order.text,
    rowCount: rows.length,
    pageSize,
    hasNext,
    cut,
  })
  const truncated = cut && (rows.length < pageSize || !hasNext)
  if (!truncated) {
    return (
      <p role="status" className="text-13 text-muted-foreground">
        {reason}
      </p>
    )
  }
  const covered = order.newest ? partialNote(rows, undefined) : null
  return (
    <div
      role="status"
      className="flex flex-wrap items-center gap-3 rounded-card border py-2 pr-2 pl-3 text-13"
    >
      <StatusLabel tone="warning">Partial</StatusLabel>
      <p className="min-w-0 flex-1">
        {reason}
        {covered !== null ? ` ${covered.text}` : null}
      </p>
      {covered !== null ? (
        <Button
          type="button"
          variant="outline"
          size="sm"
          className="h-auto min-h-7 max-w-full py-1 text-left font-normal whitespace-normal tabular-nums narrow:min-h-11"
          onClick={() => update({ from: covered.from, to: covered.to })}
        >
          Keep only {covered.covers}
        </Button>
      ) : null}
    </div>
  )
}

const keepSelectionLabel = "Keep only the selection"

function KeepSelectionButton({
  next,
  onKeep,
}: {
  next: Partial<TraceSearch> | null
  onKeep: (next: Partial<TraceSearch>) => void
}) {
  if (next === null) {
    return (
      <Tooltip>
        <TooltipTrigger render={<span className="inline-flex" />}>
          <Button type="button" variant="outline" size="xs" disabled>
            {keepSelectionLabel}
          </Button>
        </TooltipTrigger>
        <TooltipContent>
          Cannot add duration bounds to this query.
        </TooltipContent>
      </Tooltip>
    )
  }
  return (
    <Button
      type="button"
      variant="outline"
      size="xs"
      onClick={() => onKeep(next)}
    >
      {keepSelectionLabel}
    </Button>
  )
}

function SelectableTraceTable({
  datasource,
  search,
  update,
  rows,
  p95,
  label,
  fitWindow,
  pager,
}: {
  datasource: DatasourceStatus
  search: TraceSearch
  update: UpdateSearch
  rows: TraceRow[]
  p95: number | null | undefined
  label: string
  fitWindow: boolean
  pager: ReactElement
}) {
  const range = searchRange(search)
  const panel = tracesPanelFor({
    id: "traces",
    title: tracePanelTitle(search),
    datasource: datasource.uid,
    type: datasource.type,
    query: tracePanelQuery(datasource.type, search),
    y: 0,
  })
  const [selection, setSelection] = useState<Selection | null>(null)
  const sortControl: TraceSortControl | undefined =
    datasource.type === "clickhouse"
      ? {
          value: decodeSort(search.sort),
          onChange: (next) => {
            setSelection(null)
            update({ sort: encodeSort(next) })
          },
        }
      : undefined

  function keep(next: Partial<TraceSearch>) {
    setSelection(null)
    update(next)
  }

  return (
    <TraceTable
      rows={rows}
      datasourceUid={datasource.uid}
      range={range}
      p95Ms={p95}
      p95Label={label}
      fitWindow={fitWindow}
      pager={pager}
      sortControl={sortControl}
      headerActions={
        <>
          <AddToDashboardAction panel={panel} />
          <AddToObservationAction range={range} panel={panel} />
        </>
      }
      footerNote={
        p95 === undefined || p95 === null
          ? undefined
          : `${durationText(p95)} ${label}`
      }
      selection={selection}
      onSelectionChange={setSelection}
      selectionActions={
        selection === null ? undefined : (
          <KeepSelectionButton
            next={keepSelectionSearch(datasource.type, search, selection)}
            onKeep={keep}
          />
        )
      }
      selectionPanel={
        selection === null || !hasTraceStats(datasource.type) ? undefined : (
          <ComparePanel
            datasource={datasource}
            rows={rows}
            selection={selection}
            range={range}
            filterFor={(difference) =>
              attributeFilter(
                datasource.type,
                search,
                difference.attribute,
                difference.value
              )
            }
            onFilter={keep}
          />
        )
      }
    />
  )
}
