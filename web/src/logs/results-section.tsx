import { useCallback, useMemo, useState, type ReactNode } from "react"
import { useQuery } from "@tanstack/react-query"

import { useNarrow } from "@/lib/use-narrow"
import { EmptyState } from "@/components/empty-state"
import { Pager } from "@/components/pager"
import { StatusLabel } from "@/components/status-label"
import { Alert, AlertDescription } from "@/components/ui/alert"
import { Button } from "@/components/ui/button"
import { Skeleton } from "@/components/ui/skeleton"
import { Tabs, TabsList, TabsTrigger } from "@/components/ui/tabs"
import type { PanelDataResponse } from "@/dashboards/queries"
import { useDatasources } from "@/datasources/queries"
import {
  defaultPageSize,
  pagesByOffset,
  pageStateOf,
  totalText,
  windowNote,
  type PageState,
} from "@/lib/paging"
import { lowerFirst } from "@/lib/text"
import { rangePhrase } from "@/lib/time"
import type { LogSelection } from "@/panels/logs/logs-panel"

import { typeName } from "./datasource-picker"
import {
  exploreErrorText,
  failedNote,
  offlineText,
  shownError,
  waitsOffline,
} from "./explore"
import { rowCount } from "./frames"
import { columnList, columnsText } from "./line-fields"
import { LogsResults, openingView, type ResultsView } from "./logs-results"
import { isPlainResult, PlainTable } from "./plain-table"
import { PatternsTabLabel, PatternsView } from "./patterns-view"
import { isSearchFamily } from "./search"
import { TailBody } from "./tail-body"
import { defaultLanguage } from "./query-form"
import { unreadableKql } from "./query-problem"
import { traceDatasourceFor } from "./trace-link"
import { useElementSize } from "@/lib/use-element-size"
import {
  logVolumeQuery,
  newestBucketWith,
  newestLevelsMove,
  volumeKinds,
} from "./volume"
import { useLogsWorkspace } from "./workspace"

const skeletonRows = [0, 1, 2, 3, 4]

function count(value: number): string {
  return value.toLocaleString("en")
}

function tookText(elapsedMs: number | undefined): string {
  return elapsedMs === undefined ? "" : ` in ${(elapsedMs / 1000).toFixed(1)} s`
}

function hitsText(
  data: PanelDataResponse,
  state: PageState,
  type: string,
  levelsPicked: boolean
): string {
  const noun = isSearchFamily(type) ? "hits" : "lines"
  const levels = levelsPicked ? ", counting every level" : ""
  return `${totalText(state, noun)}${tookText(data.meta.elapsed_ms)}${levels}`
}

function pagingNote(type: string, state: PageState): string | undefined {
  if (isSearchFamily(type))
    return windowNote(state, typeName(type)) ?? undefined
  return undefined
}

function withNote(note: string | undefined): { note?: string } {
  return note === undefined ? {} : { note }
}

export function ResultSkeleton() {
  return (
    <div aria-busy="true" className="flex flex-col gap-2">
      {skeletonRows.map((row) => (
        <Skeleton key={row} className="h-5" />
      ))}
    </div>
  )
}

type ShownPage = { data: PanelDataResponse; state: PageState }

function useShownRun() {
  const { datasource, effectiveQuery, range, results, paging, tail } =
    useLogsWorkspace()
  const resultsScope = `${effectiveQuery ?? ""}|${range.from}|${range.to}|${paging.pageSize}`
  const [lastGood, setLastGood] = useState<{
    scope: string
    data: PanelDataResponse
  } | null>(null)
  const fresh =
    results.data !== undefined && !results.isPlaceholderData
      ? results.data
      : undefined
  if (fresh !== undefined && lastGood?.data !== fresh) {
    setLastGood({ scope: resultsScope, data: fresh })
  }
  const failure = shownError(results)
  const kept =
    failure !== null && lastGood?.scope === resultsScope
      ? lastGood.data
      : undefined
  const data = results.data ?? kept
  const frames = data?.frames
  const lines = frames ? rowCount(frames) : 0
  const page: ShownPage | null =
    tail.shown || data === undefined
      ? null
      : {
          data,
          state: pageStateOf(
            data.meta.page,
            lines,
            pagesByOffset(datasource.type),
            {
              page: paging.page,
              pageSize: paging.pageSize,
              truncated: data.meta.truncated,
            }
          ),
        }
  return { data, lines, page, failed: failure !== null && kept === undefined }
}

type ShownRun = ReturnType<typeof useShownRun>

function useNewestLevels(page: ShownPage | null) {
  const { datasource, effectiveQuery, range, levels, update } =
    useLogsWorkspace()
  const cachedVolume = useQuery({
    ...logVolumeQuery(datasource.uid, {
      query: effectiveQuery ?? "",
      from: range.from,
      to: range.to,
    }),
    enabled: false,
  })
  const newest =
    cachedVolume.data === undefined || levels.hidden.size === 0
      ? null
      : newestBucketWith(
          cachedVolume.data,
          volumeKinds.filter((kind) => !levels.hidden.has(kind))
        )
  const move = newestLevelsMove(newest, range, page?.state ?? null)
  return move === null ? undefined : () => update(move)
}

function useResultsView() {
  const { search, update } = useLogsWorkspace()
  const phone = useNarrow()
  const [localView, setView] = useState<ResultsView>(() => openingView(phone))
  const view = useMemo(
    () => ({ ...localView, order: search.order ?? ("newest" as const) }),
    [localView, search.order]
  )
  const onViewChange = useCallback(
    ({ order, ...change }: Partial<ResultsView>) => {
      setView((current) => ({ ...current, ...change }))
      if (order !== undefined) {
        update({ order: order === "oldest" ? "oldest" : undefined })
      }
    },
    [update]
  )
  const columns = useMemo(() => columnList(search.cols), [search.cols])
  const onColumnsChange = useCallback(
    (names: string[]) => {
      setView((current) =>
        current.columnSort !== null && !names.includes(current.columnSort.name)
          ? { ...current, columnSort: null }
          : current
      )
      update({ cols: columnsText(names) }, { replace: true })
    },
    [update]
  )
  const onLinkedChange = useCallback(
    (line: string | undefined) => update({ line }, { replace: true }),
    [update]
  )
  return { view, onViewChange, columns, onColumnsChange, onLinkedChange }
}

function useListProps(run: ShownRun) {
  const { datasource, search, tail, detail, levels } = useLogsWorkspace()
  const allDatasources = useDatasources()
  const { view, ...changes } = useResultsView()
  const onNewestLevels = useNewestLevels(run.page)
  return {
    datasource,
    traceDatasource: traceDatasourceFor(datasource, allDatasources.data ?? []),
    selectedKey: detail.selection?.entry.key ?? null,
    onSelect: detail.select,
    onContext: (selection: LogSelection) => detail.select(selection, "context"),
    detailsId: detail.drawerId,
    view: tail.shown
      ? { ...view, order: "oldest" as const, columnSort: null }
      : view,
    ...changes,
    linkedId: search.line,
    hiddenLevels: levels.hidden,
    onShowAllLevels: levels.clear,
    onNewestLevels,
  }
}

function ResultsBody({ run, height }: { run: ShownRun; height: number }) {
  const { datasource, search, mode, tail } = useLogsWorkspace()
  const list = useListProps(run)
  if (search.view === "patterns") return <PatternsView />
  if (search.q === undefined) {
    if (mode === "ask") return null
    return <EmptyState title="Write a query and press Run" />
  }
  if (
    unreadableKql(search.q, datasource.type, defaultLanguage(datasource)) !==
    null
  ) {
    return (
      <p className="p-3 text-13 text-muted-foreground">
        Nothing ran, because the query above cannot be read.
      </p>
    )
  }
  if (tail.shown) {
    return (
      <TailBody
        key={tail.buffer.startedAt}
        buffer={tail.buffer}
        noun={isSearchFamily(datasource.type) ? "documents" : "lines"}
        connection={tail.connection}
        onResume={tail.start}
        onLeave={tail.leave}
        results={list}
      />
    )
  }
  return <RunResults run={run} height={height} list={list} />
}

function RunResults({
  run,
  height,
  list,
}: {
  run: ShownRun
  height: number
  list: ReturnType<typeof useListProps>
}) {
  const { range, results } = useLogsWorkspace()
  const { data, lines } = run
  if (waitsOffline(results) && !results.data) {
    return <p className="p-3 text-13 text-muted-foreground">{offlineText}</p>
  }
  if (run.failed) {
    return (
      <p className="p-3 text-13 text-muted-foreground">{failedNote("above")}</p>
    )
  }
  if (data === undefined) {
    return (
      <div className="p-3">
        <ResultSkeleton />
      </div>
    )
  }
  if (lines === 0 && data.meta.rows > 0) {
    return (
      <p role="alert" className="p-3 text-13 text-status-critical">
        The server returned {count(data.meta.rows)} rows, but none could be
        shown here. Run the query again.
      </p>
    )
  }
  if (lines === 0) {
    return (
      <div className="flex flex-col gap-1 p-3 text-13 text-muted-foreground">
        <p>No lines {rangePhrase(range.from, range.to)}.</p>
        {data.meta.hint === undefined ? null : <p>{data.meta.hint}</p>}
      </div>
    )
  }
  const [plain] = data.frames
  if (isPlainResult(data) && plain !== undefined)
    return <PlainTable frame={plain} />
  return height > 0 ? (
    <LogsResults frames={data.frames} height={height} {...list} />
  ) : null
}

function ResultsTabs() {
  const { search, tail, update } = useLogsWorkspace()
  const { q } = search
  return (
    <Tabs
      value={search.view === "patterns" ? "patterns" : "documents"}
      onValueChange={(next) => {
        if (next === "patterns") tail.stop()
        update({ view: next === "patterns" ? "patterns" : undefined })
      }}
    >
      <TabsList>
        <TabsTrigger value="documents">Documents</TabsTrigger>
        <span
          title={q === undefined ? "Run a query first." : undefined}
          className="flex h-full"
        >
          <TabsTrigger value="patterns" disabled={q === undefined}>
            <PatternsTabLabel />
          </TabsTrigger>
        </span>
      </TabsList>
    </Tabs>
  )
}

function TailError({
  error,
  onRestart,
}: {
  error: unknown
  onRestart: () => void
}) {
  return (
    <div className="p-3">
      <Alert variant="destructive">
        <AlertDescription className="flex flex-col items-start gap-2">
          Live tail stopped: {lowerFirst(exploreErrorText(error))}
          <Button type="button" variant="outline" size="xs" onClick={onRestart}>
            Start again
          </Button>
        </AlertDescription>
      </Alert>
    </div>
  )
}

function ResultsFooter({ page: { data, state } }: { page: ShownPage }) {
  const { datasource, paging, results, update } = useLogsWorkspace()
  if (state.rows === 0 && !state.hasPrev) return null
  return (
    <div className="flex flex-col border-t border-border px-4">
      {paging.lostPage !== null ? (
        <p role="status" className="pt-2 text-13 text-muted-foreground">
          Page {paging.lostPage} could not be restored; showing page{" "}
          {paging.page}
        </p>
      ) : null}
      {data.meta.partial && isSearchFamily(datasource.type) ? (
        <div className="pt-2">
          <StatusLabel tone="warning">
            Some shards did not answer; counts may be low
          </StatusLabel>
        </div>
      ) : null}
      <Pager
        state={state}
        noun={isSearchFamily(datasource.type) ? "hits" : "lines"}
        rangeOnly
        {...withNote(pagingNote(datasource.type, state))}
        busy={results.isFetching}
        navigation={{
          kind: "buttons",
          onPage: (next) => update({ page: next }),
          onPageSize: (size) =>
            update({
              page_size: size === defaultPageSize ? undefined : size,
            }),
        }}
      />
    </div>
  )
}

export function ResultsSection({ actions }: { actions: ReactNode }) {
  const { datasource, search, results, tail, levels } = useLogsWorkspace()
  const { ref, height } = useElementSize<HTMLDivElement>()
  const patterns = search.view === "patterns"
  const run = useShownRun()
  const { page } = run
  const hits =
    page === null
      ? null
      : hitsText(page.data, page.state, datasource.type, levels.hidden.size > 0)

  return (
    <section
      aria-label="Results"
      aria-busy={results.isFetching || tail.isFetching}
      className="flex min-w-0 flex-1 flex-col"
    >
      <div className="flex min-h-11 flex-wrap items-center gap-x-3 gap-y-1 border-b border-border px-4 py-1.5">
        <ResultsTabs />
        {hits === null ? null : (
          <p className="text-13 text-muted-foreground tabular-nums narrow:order-last narrow:w-full">
            {hits}
          </p>
        )}
        <div className="ml-auto flex flex-wrap items-center gap-2">
          {actions}
        </div>
      </div>
      {tail.error ? (
        <TailError error={tail.error} onRestart={tail.start} />
      ) : null}
      <div
        ref={ref}
        role="tabpanel"
        aria-label={patterns ? "Patterns" : "Documents"}
        className="relative min-h-0 flex-1 overflow-auto"
      >
        <div className="absolute inset-0 flex flex-col">
          <ResultsBody run={run} height={height} />
        </div>
      </div>
      {patterns || page === null ? null : <ResultsFooter page={page} />}
    </section>
  )
}
