import {
  useCallback,
  useEffect,
  useMemo,
  useReducer,
  useRef,
  useState,
  type ComponentProps,
  type ReactNode,
  type UIEvent,
} from "react"
import { useQuery } from "@tanstack/react-query"

import { useNarrow } from "@/lib/use-narrow"
import { EmptyState } from "@/components/empty-state"
import { Pager } from "@/components/pager"
import { StatusLabel } from "@/components/status-label"
import { Alert, AlertDescription } from "@/components/ui/alert"
import { Button } from "@/components/ui/button"
import { Skeleton } from "@/components/ui/skeleton"
import { Tabs, TabsList, TabsTrigger } from "@/components/ui/tabs"
import type { PanelDataResponse, WireFrame } from "@/dashboards/queries"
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
import type { LogEntry } from "@/panels/logs/logs-model"
import type { LogSelection } from "@/panels/logs/logs-panel"

import { typeName } from "./datasource-picker"
import {
  exploreErrorText,
  failedNote,
  offlineText,
  shownError,
  waitsOffline,
} from "./explore"
import {
  keysOf,
  oldestFirstTimes,
  rowCount,
  timesWhere,
  withoutKeys,
  type TailBuffer,
} from "./frames"
import { columnList, columnsText } from "./line-fields"
import { LogsResults, openingView, type ResultsView } from "./logs-results"
import { isPlainResult, PlainTable } from "./plain-table"
import { useUserScroll } from "./user-scroll"
import { PatternsTabLabel, PatternsView } from "./patterns-view"
import { isSearchFamily } from "./search"
import {
  arrivalMarkMs,
  recentlyArrived,
  tailExpired,
  tailPaused,
  tailReceived,
  tailResumed,
  tailStarted,
  tailSinceText,
  tailStatusText,
  type TailState,
} from "./tail-state"
import { TailVolume } from "./tail-volume"
import { defaultLanguage } from "./query-form"
import { unreadableKql } from "./query-problem"
import { traceDatasourceFor } from "./trace-link"
import { useElementSize } from "@/lib/use-element-size"
import { tailRows, type TailConnection } from "./use-live-tail"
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

type TailViewState = { tail: TailState; now: number }

type TailAction =
  | { type: "received"; keys: string[]; kept: ReadonlySet<string>; now: number }
  | { type: "paused"; now: number }
  | { type: "resumed"; now: number }
  | { type: "expired"; now: number }

function reduceTail(state: TailViewState, action: TailAction): TailViewState {
  switch (action.type) {
    case "received":
      return {
        tail: tailReceived(state.tail, action.keys, action.now, action.kept),
        now: action.now,
      }
    case "paused":
      return { ...state, tail: tailPaused(state.tail, action.now) }
    case "resumed":
      return { tail: tailResumed(state.tail, action.now), now: action.now }
    case "expired":
      return { ...state, tail: tailExpired(state.tail, action.now) }
  }
}

const bottomSlackPx = 8
const emptyKeys: ReadonlySet<string> = new Set()
const emptyTimes: ReadonlySet<number> = new Set()
const listSelector = "ul[data-logs-count]"

function withNote(note: string | undefined): { note?: string } {
  return note === undefined ? {} : { note }
}

function capitalized(text: string): string {
  return `${text.charAt(0).toUpperCase()}${text.slice(1)}`
}

function TailBody({
  buffer,
  noun,
  connection,
  onResume,
  onLeave,
  results,
}: {
  buffer: TailBuffer
  noun: string
  connection: TailConnection
  onResume: () => void
  onLeave: () => void
  results: Omit<
    ComponentProps<typeof LogsResults>,
    | "frames"
    | "height"
    | "listTitle"
    | "orderLocked"
    | "onRendered"
    | "isMarked"
    | "isNew"
    | "newSince"
  >
}) {
  const {
    ref: regionRef,
    node: region,
    height,
  } = useElementSize<HTMLDivElement>()
  const [state, dispatch] = useReducer(reduceTail, buffer, (initial) => ({
    tail: tailStarted([...initial.keys]),
    now: initial.startedAt ?? 0,
  }))
  const [frozen, setFrozen] = useState<WireFrame[] | null>(null)
  const [cleared, setCleared] = useState(emptyKeys)
  const following = useRef(true)
  const latest = useRef(buffer.frames)

  useEffect(() => {
    latest.current = buffer.frames
    dispatch({
      type: "received",
      keys: buffer.added,
      kept: buffer.keys,
      now: Date.now(),
    })
  }, [buffer])

  const marking = state.tail.arrivedAt
  useEffect(() => {
    if (marking.size === 0) return
    const timer = setTimeout(
      () => dispatch({ type: "expired", now: Date.now() }),
      arrivalMarkMs
    )
    return () => clearTimeout(timer)
  }, [marking])

  const live = frozen ?? buffer.frames
  const shown = useMemo(() => withoutKeys(live, cleared), [live, cleared])
  const lines = rowCount(shown)
  const times = useMemo(() => oldestFirstTimes(buffer.frames), [buffer.frames])
  const arrivedTimes = useMemo(
    () =>
      marking.size === 0
        ? emptyTimes
        : timesWhere(shown, (key) => recentlyArrived(state.tail, key)),
    [shown, marking, state.tail]
  )
  const isNew = useCallback(
    (entry: LogEntry) => entry.time !== null && arrivedTimes.has(entry.time),
    [arrivedTimes]
  )
  const since = state.tail.since
  const sinceTimes = useMemo(
    () =>
      since === null
        ? emptyTimes
        : timesWhere(shown, (key) => key === since.key),
    [shown, since]
  )
  const newSince = useMemo(
    () =>
      since === null || sinceTimes.size === 0
        ? undefined
        : {
            isFirst: (entry: LogEntry) =>
              entry.time !== null && sinceTimes.has(entry.time),
            label: tailSinceText(since.at),
          },
    [since, sinceTimes]
  )

  const scroller = useCallback(
    () =>
      region?.querySelector<HTMLElement>(listSelector)?.parentElement ?? null,
    [region]
  )
  const toBottom = useCallback(() => {
    const element = scroller()
    if (element) element.scrollTop = element.scrollHeight
  }, [scroller])
  const follow = useCallback(() => {
    if (following.current) toBottom()
  }, [toBottom])
  useEffect(follow)

  const userScroll = useUserScroll()

  function pause() {
    following.current = false
    setFrozen(latest.current)
    dispatch({ type: "paused", now: Date.now() })
  }

  function resume() {
    following.current = true
    setFrozen(null)
    dispatch({ type: "resumed", now: Date.now() })
    toBottom()
  }

  function onScroll(event: UIEvent<HTMLDivElement>) {
    const element = event.target
    if (
      !(element instanceof HTMLElement) ||
      !element.firstElementChild?.matches(listSelector)
    ) {
      return
    }
    const away = element.scrollHeight - element.scrollTop - element.clientHeight
    if (away > bottomSlackPx && following.current) {
      if (userScroll.recent()) pause()
    } else if (away <= bottomSlackPx && !following.current) resume()
  }

  const paused = state.tail.paused
  const pending = state.tail.pendingCount
  const singular = noun.slice(0, -1)
  const pendingNoun = pending === 1 ? singular : noun
  if (connection === "off" && lines === 0) {
    return (
      <EmptyState
        title="Live tail stopped"
        action={
          <div className="flex items-center gap-2">
            <Button
              type="button"
              variant="outline"
              size="sm"
              onClick={onResume}
            >
              Resume tail
            </Button>
            <Button type="button" variant="ghost" size="sm" onClick={onLeave}>
              Back to results
            </Button>
          </div>
        }
      >
        {cleared.size > 0
          ? `You cleared the ${noun} it received.`
          : `No ${noun} arrived while it ran.`}
      </EmptyState>
    )
  }
  return (
    <>
      <div className="flex h-7 shrink-0 items-center justify-between gap-2 px-3 text-13 text-muted-foreground">
        <p>{`Newest ${lines.toLocaleString("en")} ${noun}, oldest at the top`}</p>
        <div className="flex items-center gap-1">
          {paused ? (
            <Button type="button" variant="ghost" size="xs" onClick={resume}>
              Resume
            </Button>
          ) : null}
          <Button
            type="button"
            variant="ghost"
            size="xs"
            aria-label="Clear the lines shown"
            onClick={() => setCleared(keysOf(live))}
          >
            Clear
          </Button>
        </div>
      </div>
      <p className="h-7 shrink-0 px-3 text-13 text-muted-foreground">
        {tailStatusText(
          buffer.startedAt ?? 0,
          buffer.received,
          tailRows,
          noun,
          connection
        )}
      </p>
      <TailVolume times={times} now={state.now} noun={noun} />
      <div
        ref={regionRef}
        className="relative min-h-0 flex-1"
        onScrollCapture={onScroll}
        {...userScroll.handlers}
      >
        {lines === 0 ? (
          <p className="p-3 text-13 text-muted-foreground">
            No {noun} yet. New {noun} appear here as they arrive.
          </p>
        ) : height > 0 ? (
          <LogsResults
            {...results}
            frames={shown}
            height={height}
            listTitle="Live tail, oldest first"
            orderLocked
            onRendered={follow}
            isNew={isNew}
            newSince={newSince}
          />
        ) : null}
        {paused && pending > 0 ? (
          <Button
            type="button"
            variant="outline"
            size="sm"
            aria-label={`${pending} new ${pendingNoun} arrived while paused. Jump to the newest and resume`}
            className="absolute bottom-3 left-1/2 -translate-x-1/2 bg-popover"
            onClick={resume}
          >
            {`${pending.toLocaleString("en")} new ${pendingNoun}, jump to newest`}
          </Button>
        ) : null}
      </div>
      <p className="shrink-0 border-t border-border px-3 py-1.5 text-xs text-muted-foreground">
        {paused
          ? `Paused because you scrolled up. Resume to follow new ${noun}. `
          : ""}
        {capitalized(noun)} older than 5 minutes drop off the top
      </p>
      <p aria-live="polite" className="sr-only">
        {paused && pending > 0
          ? `${pending} new ${pendingNoun} while paused`
          : ""}
      </p>
    </>
  )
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

export function ResultsSection({ actions }: { actions: ReactNode }) {
  const {
    datasource,
    search,
    effectiveQuery,
    range,
    results,
    tail,
    mode,
    update,
    detail,
    paging,
    levels,
  } = useLogsWorkspace()
  const allDatasources = useDatasources()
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
  const { ref, height } = useElementSize<HTMLDivElement>()
  const q = search.q
  const patterns = search.view === "patterns"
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
  const failure = shownError(results)
  const kept =
    failure !== null && lastGood?.scope === resultsScope
      ? lastGood.data
      : undefined
  const data = results.data ?? kept
  const frames = data?.frames
  const lines = frames ? rowCount(frames) : 0
  const traceDatasource = traceDatasourceFor(
    datasource,
    allDatasources.data ?? []
  )
  const byOffset = pagesByOffset(datasource.type)
  const shownData = !tail.shown ? data : undefined
  const pageState =
    shownData === undefined
      ? null
      : pageStateOf(shownData.meta.page, lines, byOffset, {
          page: paging.page,
          pageSize: paging.pageSize,
          truncated: shownData.meta.truncated,
        })
  const newestMove = newestLevelsMove(newest, range, pageState)
  const hits =
    shownData === undefined || pageState === null
      ? null
      : hitsText(shownData, pageState, datasource.type, levels.hidden.size > 0)

  function resultsProps() {
    return {
      datasource,
      traceDatasource,
      selectedKey: detail.selection?.entry.key ?? null,
      onSelect: detail.select,
      onContext: (selection: LogSelection) =>
        detail.select(selection, "context"),
      detailsId: detail.drawerId,
      view: tail.shown
        ? { ...view, order: "oldest" as const, columnSort: null }
        : view,
      onViewChange,
      columns,
      onColumnsChange,
      linkedId: search.line,
      onLinkedChange,
      hiddenLevels: levels.hidden,
      onShowAllLevels: levels.clear,
      onNewestLevels:
        newestMove === null ? undefined : () => update(newestMove),
    }
  }

  function body() {
    if (patterns) return <PatternsView />
    if (q === undefined) {
      if (mode === "ask") return null
      return <EmptyState title="Write a query and press Run" />
    }
    if (
      unreadableKql(q, datasource.type, defaultLanguage(datasource)) !== null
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
          results={resultsProps()}
        />
      )
    }
    if (waitsOffline(results) && !results.data) {
      return <p className="p-3 text-13 text-muted-foreground">{offlineText}</p>
    }
    if (failure !== null && kept === undefined) {
      return (
        <p className="p-3 text-13 text-muted-foreground">
          {failedNote("above")}
        </p>
      )
    }
    if (frames === undefined) {
      return (
        <div className="p-3">
          <ResultSkeleton />
        </div>
      )
    }
    if (lines === 0 && (data?.meta.rows ?? 0) > 0) {
      return (
        <p role="alert" className="p-3 text-13 text-status-critical">
          The server returned {count(data?.meta.rows ?? 0)} rows, but none could
          be shown here. Run the query again.
        </p>
      )
    }
    if (lines === 0) {
      return (
        <div className="flex flex-col gap-1 p-3 text-13 text-muted-foreground">
          <p>No lines {rangePhrase(range.from, range.to)}.</p>
          {data?.meta.hint === undefined ? null : <p>{data.meta.hint}</p>}
        </div>
      )
    }
    const [plain] = frames
    if (data !== undefined && isPlainResult(data) && plain !== undefined)
      return <PlainTable frame={plain} />
    return height > 0 ? (
      <LogsResults frames={frames} height={height} {...resultsProps()} />
    ) : null
  }

  return (
    <section
      aria-label="Results"
      aria-busy={results.isFetching || tail.isFetching}
      className="flex min-w-0 flex-1 flex-col"
    >
      <div className="flex min-h-11 flex-wrap items-center gap-x-3 gap-y-1 border-b border-border px-4 py-1.5">
        <Tabs
          value={patterns ? "patterns" : "documents"}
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
        <div className="p-3">
          <Alert variant="destructive">
            <AlertDescription className="flex flex-col items-start gap-2">
              Live tail stopped: {lowerFirst(exploreErrorText(tail.error))}
              <Button
                type="button"
                variant="outline"
                size="xs"
                onClick={tail.start}
              >
                Start again
              </Button>
            </AlertDescription>
          </Alert>
        </div>
      ) : null}
      <div
        ref={ref}
        role="tabpanel"
        aria-label={patterns ? "Patterns" : "Documents"}
        className="relative min-h-0 flex-1 overflow-auto"
      >
        <div className="absolute inset-0 flex flex-col">{body()}</div>
      </div>
      {pageState !== null &&
      shownData !== undefined &&
      !patterns &&
      (pageState.rows > 0 || pageState.hasPrev) ? (
        <div className="flex flex-col border-t border-border px-4">
          {paging.lostPage !== null ? (
            <p role="status" className="pt-2 text-13 text-muted-foreground">
              Page {paging.lostPage} could not be restored; showing page{" "}
              {paging.page}
            </p>
          ) : null}
          {shownData.meta.partial && isSearchFamily(datasource.type) ? (
            <div className="pt-2">
              <StatusLabel tone="warning">
                Some shards did not answer; counts may be low
              </StatusLabel>
            </div>
          ) : null}
          <Pager
            state={pageState}
            noun={isSearchFamily(datasource.type) ? "hits" : "lines"}
            rangeOnly
            {...withNote(pagingNote(datasource.type, pageState))}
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
      ) : null}
    </section>
  )
}
