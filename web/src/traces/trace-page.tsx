import { useMemo, type ReactNode } from "react"
import { useQuery } from "@tanstack/react-query"
import { Link, useNavigate, useSearch } from "@tanstack/react-router"

import { ApiError } from "@/api/errors"
import { CopyButton } from "@/components/copy-button"
import { EmptyState } from "@/components/empty-state"
import { PageHeader } from "@/components/page-header"
import { Alert, AlertDescription } from "@/components/ui/alert"
import { Button, buttonVariants } from "@/components/ui/button"
import { Skeleton } from "@/components/ui/skeleton"
import { downloadFile } from "@/dashboards/export-spec"
import type { PanelDataResponse, WireFrame } from "@/dashboards/queries"
import {
  TimeRangeControl,
  type TimeRangeValue,
} from "@/dashboards/time-range-picker"
import { NoDatasource } from "@/datasources/no-datasource"
import { useDatasources, type DatasourceStatus } from "@/datasources/queries"
import { useDocumentTitle } from "@/lib/document-title"
import { tracesLink, traceUrl } from "@/lib/links"
import { rangePhrase } from "@/lib/time"
import { cn } from "@/lib/utils"
import { appUrl } from "@/lib/workspace-base"
import { eligibleDatasources } from "@/logs/datasource-picker"
import {
  exploreErrorText,
  offlineText,
  shownError,
  waitsOffline,
} from "@/logs/explore"
import { usePrepared } from "@/logs/prepared"
import { traceModel } from "@/panels/traces/trace-model"
import type { SearchLink } from "@/panels/traces/traces-panel"
import type { DataPanel } from "@/spec"

import {
  canSearchTraces,
  normaliseTraceId,
  traceViewDatasource,
  traceViewRange,
  type TraceViewSearch,
} from "./search"
import { traceQLAttribute } from "./search-query"
import { TraceExplorer } from "./trace-explorer"
import { TraceHeader, type PageActions } from "./trace-header"
import { traceNotes, traceQuery } from "./trace-query"

const skeletonRows = [0, 1, 2, 3, 4, 5]
const pageMaxSpans = 20000

type SearchUpdate = (next: Partial<TraceViewSearch>, replace?: boolean) => void

function useTraceViewSearch() {
  const search = useSearch({ from: "/_authed/_shell/t/$traceId" })
  const navigate = useNavigate({ from: "/t/$traceId" })
  const update: SearchUpdate = (next, replace = false) =>
    void navigate({ search: (state) => ({ ...state, ...next }), replace })
  return { search, update }
}

export function TracePage({ traceId }: { traceId: string }) {
  const id = normaliseTraceId(traceId)
  if (id === null) return <InvalidTraceId />
  return <TraceForId id={id} />
}

function InvalidTraceId() {
  useDocumentTitle("Trace - Observebase")
  return (
    <>
      <PageHeader title="Trace" />
      <p className="text-13 text-muted-foreground">This is not a trace id.</p>
    </>
  )
}

function TraceForId({ id }: { id: string }) {
  const { search, update } = useTraceViewSearch()
  const datasources = useDatasources()
  const eligible = eligibleDatasources(datasources.data, canSearchTraces)
  const datasource = traceViewDatasource(eligible, search.ds)
  const range = traceViewRange(search)
  const link = datasource
    ? appUrl(traceUrl(id, datasource.uid, range, search.span))
    : null
  const actions: PageActions = {
    time: <TimeRangeControl value={range} onChange={update} />,
    link,
    share:
      link !== null ? (
        <CopyButton size="icon" text={link} label="Copy link" />
      ) : (
        <Link
          to="/traces"
          className={cn(buttonVariants({ variant: "outline" }))}
        >
          Search traces
        </Link>
      ),
  }

  return (
    <div className="flex h-full min-h-0 flex-col gap-3">
      {datasources.isPending ? (
        <>
          <TraceHeader id={id} datasource={datasource} actions={actions} />
          <TraceSkeleton />
        </>
      ) : datasource ? (
        <TraceResult
          datasource={datasource}
          others={eligible.filter((source) => source.uid !== datasource.uid)}
          id={id}
          search={search}
          update={update}
          actions={actions}
        />
      ) : (
        <>
          <TraceHeader id={id} datasource={datasource} actions={actions} />
          {eligible.length === 0 ? (
            <NoDatasource framed title="No traces datasource is configured." />
          ) : (
            <EmptyState
              framed
              title="Which source holds this trace?"
              action={
                <SourceChoices
                  sources={eligible}
                  onPick={(ds) => update({ ds })}
                />
              }
            >
              The link names no traces source, so choose one to look the trace
              up in.
            </EmptyState>
          )}
        </>
      )}
    </div>
  )
}

function TraceSkeleton() {
  return (
    <div aria-busy="true" className="flex flex-col gap-2">
      {skeletonRows.map((row) => (
        <Skeleton key={row} className="h-6" />
      ))}
    </div>
  )
}

function SourceChoices({
  sources,
  label = (name) => name,
  onPick,
}: {
  sources: readonly DatasourceStatus[]
  label?: (name: string) => string
  onPick: (uid: string) => void
}) {
  return (
    <div className="flex flex-wrap justify-center gap-2">
      {sources.map((source) => (
        <Button
          key={source.uid}
          type="button"
          variant="outline"
          size="sm"
          onClick={() => onPick(source.uid)}
        >
          {label(source.name)}
        </Button>
      ))}
    </div>
  )
}

function TraceResult({
  datasource,
  others,
  id,
  search,
  update,
  actions,
}: {
  datasource: DatasourceStatus
  others: readonly DatasourceStatus[]
  id: string
  search: TraceViewSearch
  update: SearchUpdate
  actions: PageActions
}) {
  const range = traceViewRange(search)
  const result = useQuery(traceQuery(datasource.uid, id, range))
  const missing = (
    <TraceMissing
      id={id}
      datasource={datasource}
      others={others}
      range={range}
      update={update}
      actions={actions}
    />
  )
  if (waitsOffline(result) && !result.data) {
    return (
      <>
        <TraceHeader id={id} datasource={datasource} actions={actions} />
        <p className="text-13 text-muted-foreground">{offlineText}</p>
      </>
    )
  }
  const error = shownError(result)
  if (error !== null) {
    if (error instanceof ApiError && error.status === 404) {
      return missing
    }
    return (
      <>
        <TraceHeader id={id} datasource={datasource} actions={actions} />
        <Alert variant="destructive">
          <AlertDescription className="flex flex-col items-start gap-2">
            {exploreErrorText(error)}
            <Button
              type="button"
              variant="outline"
              size="xs"
              onClick={() => void result.refetch()}
            >
              Retry
            </Button>
          </AlertDescription>
        </Alert>
      </>
    )
  }
  if (!result.data) {
    return (
      <>
        <TraceHeader id={id} datasource={datasource} actions={actions} />
        <TraceSkeleton />
      </>
    )
  }
  return (
    <TraceWaterfall
      id={id}
      datasource={datasource}
      range={range}
      data={result.data}
      missing={missing}
      openId={search.span ?? null}
      onOpenIdChange={(span) => update({ span: span ?? undefined }, true)}
      actions={actions}
    />
  )
}

function TraceMissing({
  id,
  datasource,
  others,
  range,
  update,
  actions,
}: {
  id: string
  datasource: DatasourceStatus
  others: readonly DatasourceStatus[]
  range: TimeRangeValue
  update: SearchUpdate
  actions: PageActions
}) {
  return (
    <>
      <TraceHeader id={id} datasource={datasource} actions={actions} />
      <EmptyState
        framed
        title={`No spans for this trace in ${datasource.name} ${rangePhrase(range.from, range.to)}.`}
        action={
          <div className="flex flex-col items-center gap-3">
            <div className="flex flex-wrap justify-center gap-2">
              <Button
                type="button"
                variant="outline"
                size="sm"
                onClick={() => update({ from: "now-7d", to: "now" })}
              >
                Last 7 days
              </Button>
              <Link
                {...tracesLink(datasource.uid)}
                className={cn(
                  buttonVariants({ variant: "outline", size: "sm" })
                )}
              >
                Search {datasource.name}
              </Link>
            </div>
            {others.length === 0 ? null : (
              <SourceChoices
                sources={others}
                label={(name) => `Try ${name}`}
                onPick={(ds) => update({ ds })}
              />
            )}
          </div>
        }
      />
    </>
  )
}

function tempoSearchLink(uid: string): SearchLink {
  return (attribute, negate) => ({
    uid,
    q: traceQLAttribute(
      attribute.source,
      attribute.key,
      attribute.text,
      negate
    ),
  })
}

function downloadTrace(id: string, data: PanelDataResponse) {
  downloadFile(
    new Blob([JSON.stringify(data, null, 2) + "\n"], {
      type: "application/json",
    }),
    `trace-${id}.json`
  )
}

function TraceWaterfall({
  id,
  datasource,
  range,
  data,
  missing,
  openId,
  onOpenIdChange,
  actions,
}: {
  id: string
  datasource: DatasourceStatus
  range: TimeRangeValue
  data: PanelDataResponse
  missing: ReactNode
  openId: string | null
  onOpenIdChange: (id: string | null) => void
  actions: PageActions
}) {
  const panel = useMemo<DataPanel>(
    () => ({
      id: "trace",
      type: "traces",
      title: "Trace",
      datasource: datasource.uid,
      gridPos: { x: 0, y: 0, w: 24, h: 20 },
      queries: [{ query: "" }],
    }),
    [datasource.uid]
  )
  const frames: WireFrame[] = data.frames
  const prepared = usePrepared(panel, frames)
  const model = useMemo(() => {
    const built = traceModel(prepared.frames, prepared.fields, {
      maxSpans: pageMaxSpans,
    })
    if (built.reason !== null) return built
    return { ...built, notes: [...traceNotes(data.meta), ...built.notes] }
  }, [prepared.frames, prepared.fields, data.meta])
  const searchLink = useMemo(
    () =>
      datasource.type === "tempo" ? tempoSearchLink(datasource.uid) : undefined,
    [datasource.type, datasource.uid]
  )
  if (model.reason !== null || model.spans.length === 0) return missing
  return (
    <TraceExplorer
      id={id}
      datasource={datasource}
      range={range}
      meta={data.meta}
      model={model}
      searchLink={searchLink}
      openId={openId}
      onOpenIdChange={onOpenIdChange}
      onDownload={() => downloadTrace(id, data)}
      actions={actions}
    />
  )
}
