import {
  useEffect,
  useId,
  useMemo,
  useRef,
  useState,
  type KeyboardEvent,
} from "react"
import { LogsIcon } from "lucide-react"

import { useNarrow } from "@/lib/use-narrow"
import { StatusLabel } from "@/components/status-label"
import type { PanelDataResponse } from "@/dashboards/queries"
import type { TimeRangeValue } from "@/dashboards/time-range-picker"
import { useDatasources, type DatasourceStatus } from "@/datasources/queries"
import { useElementSize } from "@/lib/use-element-size"
import { foldGroups, foldThreshold } from "@/panels/traces/fold"
import {
  collapsedBesideErrors,
  criticalPath,
  errorAncestors,
  filterSpans,
  spanFilters,
  type SpanFilters,
} from "@/panels/traces/span-filters"
import { visibleSpans, type Span } from "@/panels/traces/trace-model"
import {
  kindLine,
  SpanDetails,
  TraceView,
  type SearchLink,
} from "@/panels/traces/traces-panel"
import { SidePanel } from "@/shell/side-panel"

import { ActionButton } from "./action-button"
import { AddToObservationAction } from "./add-to-observation-action"
import { wholeTrace, type Zoom } from "./minimap"
import {
  TraceHeader,
  type PageActions,
  type TraceModelData,
} from "./trace-header"
import { TraceLogsSection } from "./trace-logs-tab"
import { TraceMenu } from "./trace-menu"
import { TraceMinimap } from "./trace-minimap"
import { traceByIdQuery, tracesPanelFor } from "./trace-panel"
import { criticalPathDisabledText, traceNotice } from "./trace-query"
import { serviceList } from "./trace-services"
import { ServiceLegend, TraceToolbar } from "./trace-toolbar"

const noFilters = spanFilters({})
const noIds: ReadonlySet<string> = new Set()
const noDatasources: readonly DatasourceStatus[] = []

function isFormField(target: EventTarget | null): boolean {
  return (
    target instanceof HTMLElement &&
    target.closest("input, textarea, select, [contenteditable]") !== null
  )
}

function asksForSearch(event: KeyboardEvent): boolean {
  return (
    event.key === "/" &&
    !event.metaKey &&
    !event.ctrlKey &&
    !event.altKey &&
    !isFormField(event.target)
  )
}

function matchAfter(
  matchIds: readonly string[],
  current: number | null,
  step: 1 | -1
): string | undefined {
  if (current === null) return matchIds.at(step === 1 ? 0 : -1)
  return matchIds[(current + step + matchIds.length) % matchIds.length]
}

function useSpanView(spans: Span[], openId: string | null) {
  const [search, setSearch] = useState("")
  const [errorsOnly, setErrorsOnly] = useState(false)
  const [hiddenServices, setHiddenServices] =
    useState<ReadonlySet<string>>(noIds)
  const [collapsed, setCollapsed] = useState<ReadonlySet<string>>(noIds)
  const collapsedBeforeErrors = useRef<ReadonlySet<string>>(noIds)

  const filters = useMemo<SpanFilters>(
    () => ({
      ...noFilters,
      search: search.trim(),
      serviceNames: [...hiddenServices],
      excludeServices: true,
    }),
    [search, hiddenServices]
  )
  const { matched } = useMemo(
    () => filterSpans(spans, filters),
    [spans, filters]
  )
  const dimmed = useMemo(() => {
    if (!errorsOnly) return undefined
    const kept = errorAncestors(spans)
    return new Set(
      spans.filter((span) => !kept.has(span.id)).map((span) => span.id)
    )
  }, [spans, errorsOnly])
  const rows = useMemo(() => visibleSpans(spans, collapsed), [spans, collapsed])
  const matchIds = useMemo(() => {
    if (filters.search === "" || matched === null) return []
    return rows.filter((span) => matched.has(span.id)).map((span) => span.id)
  }, [rows, matched, filters.search])

  const openIndex = openId === null ? -1 : matchIds.indexOf(openId)

  return {
    search,
    setSearch,
    errorsOnly,
    changeErrorsOnly: (next: boolean) => {
      setErrorsOnly(next)
      if (next) {
        collapsedBeforeErrors.current = collapsed
        setCollapsed(collapsedBesideErrors(spans))
      } else {
        setCollapsed(collapsedBeforeErrors.current)
      }
    },
    hiddenServices,
    toggleService: (name: string) =>
      setHiddenServices((current) => {
        const next = new Set(current)
        if (!next.delete(name)) next.add(name)
        return next
      }),
    collapsed,
    setCollapsed,
    collapseAll: () =>
      setCollapsed(
        new Set(spans.filter((span) => span.hasChildren).map((span) => span.id))
      ),
    expandAll: () => setCollapsed(noIds),
    filters,
    matched,
    dimmed,
    matchIds,
    matchIndex: openIndex === -1 ? null : openIndex,
  }
}

function useSidePanels({
  spans,
  openId,
  onOpenIdChange,
  besideRows,
  container,
}: {
  spans: readonly Span[]
  openId: string | null
  onOpenIdChange: (id: string | null) => void
  besideRows: boolean
  container: HTMLElement | null
}) {
  const [logsOpen, setLogsOpen] = useState(false)
  const openedFrom = useRef<HTMLElement | null>(null)
  const closedSpan = useRef<string | null>(null)
  const chosenSpan = useMemo(
    () =>
      openId === null ? undefined : spans.find((span) => span.id === openId),
    [spans, openId]
  )
  const openSpan = besideRows && !logsOpen ? chosenSpan : undefined
  const spanPanelOpen = openSpan !== undefined

  useEffect(() => {
    if (spanPanelOpen || closedSpan.current === null) return
    const row = container?.querySelector<HTMLElement>(
      `[data-span-id="${CSS.escape(closedSpan.current)}"]`
    )
    closedSpan.current = null
    row?.focus()
  }, [spanPanelOpen, container])

  function changeOpenId(next: string | null) {
    if (next === null) {
      closedSpan.current = besideRows ? openId : null
    } else {
      if (openId === null) {
        openedFrom.current =
          document.activeElement instanceof HTMLElement
            ? document.activeElement
            : null
      }
      closedSpan.current = null
      setLogsOpen(false)
    }
    onOpenIdChange(next)
  }

  return {
    openSpan,
    openedFrom,
    changeOpenId,
    logsOpen,
    openLogs: () => {
      onOpenIdChange(null)
      setLogsOpen(true)
    },
    closeLogs: () => setLogsOpen(false),
  }
}

export function TraceExplorer({
  id,
  datasource,
  range,
  meta,
  model,
  searchLink,
  openId,
  onOpenIdChange,
  onDownload,
  actions,
}: {
  id: string
  datasource: DatasourceStatus
  range: TimeRangeValue
  meta: PanelDataResponse["meta"]
  model: TraceModelData
  searchLink: SearchLink | undefined
  openId: string | null
  onOpenIdChange: (id: string | null) => void
  onDownload: () => void
  actions: PageActions
}) {
  const { ref, node, width, height } = useElementSize<HTMLDivElement>()
  const attributes = useNarrow() ? "inline" : "external"
  const detailsId = useId()
  const searchRef = useRef<HTMLInputElement>(null)
  const logsTrigger = useRef<HTMLButtonElement>(null)
  const [showPath, setShowPath] = useState(false)
  const [zoom, setZoom] = useState<Zoom>(wholeTrace)
  const datasources = useDatasources()
  const all = datasources.data ?? noDatasources
  const spans = model.spans
  const view = useSpanView(spans, openId)
  const panels = useSidePanels({
    spans,
    openId,
    onOpenIdChange,
    besideRows: attributes === "external",
    container: node,
  })
  const pathIds = useMemo(() => criticalPath(spans), [spans])
  const services = useMemo(() => serviceList(spans), [spans])
  const groups = useMemo(() => foldGroups(spans, foldThreshold), [spans])
  const folded = groups.size > 0
  const notice = traceNotice(meta, spans.length, folded)
  const keptPanel = tracesPanelFor({
    id: "trace",
    title: `Trace ${id.slice(0, 8)}`,
    datasource: datasource.uid,
    type: datasource.type,
    query: traceByIdQuery(datasource.type, id),
    y: 0,
  })

  const openMatch = (step: 1 | -1) => {
    const next = matchAfter(view.matchIds, view.matchIndex, step)
    if (next !== undefined) panels.changeOpenId(next)
  }

  function onKeyDown(event: KeyboardEvent<HTMLDivElement>) {
    if (!asksForSearch(event)) return
    event.preventDefault()
    searchRef.current?.focus()
  }

  const { openSpan } = panels
  const status = showPath
    ? `Critical path on: ${pathIds.size.toLocaleString("en")} outlined spans, ${(spans.length - pathIds.size).toLocaleString("en")} dimmed.`
    : ""

  return (
    <div className="flex min-h-0 flex-1 flex-col gap-3" onKeyDown={onKeyDown}>
      <TraceHeader
        id={id}
        datasource={datasource}
        model={model}
        traceActions={{
          logs: (
            <ActionButton
              ref={logsTrigger}
              collapses
              label="Logs for this trace"
              icon={<LogsIcon aria-hidden="true" />}
              onClick={panels.openLogs}
            />
          ),
          keep: (
            <AddToObservationAction
              size="default"
              range={range}
              panel={keptPanel}
              collapses
            />
          ),
          more: (
            <TraceMenu
              panel={keptPanel}
              link={actions.link}
              onDownload={onDownload}
            />
          ),
        }}
        actions={actions}
      />
      {notice !== null ? (
        <p
          role="status"
          className="rounded-card border border-border p-3 text-13"
        >
          <StatusLabel tone="warning">{notice}</StatusLabel>
        </p>
      ) : null}
      <TraceToolbar
        search={view.search}
        onSearchChange={view.setSearch}
        searchRef={searchRef}
        matchIndex={view.matchIndex}
        matchCount={view.matchIds.length}
        criticalPath={showPath}
        onCriticalPathChange={setShowPath}
        criticalPathDisabled={criticalPathDisabledText(meta)}
        errorsOnly={view.errorsOnly}
        onErrorsOnlyChange={view.changeErrorsOnly}
        onCollapseAll={view.collapseAll}
        onExpandAll={view.expandAll}
        onPrevMatch={() => openMatch(-1)}
        onNextMatch={() => openMatch(1)}
      />
      <div
        ref={ref}
        className="min-h-64 min-w-0 flex-1 rounded-card border border-border narrow:min-h-[36rem]"
      >
        {width > 0 && height > 0 ? (
          <TraceView
            model={model}
            filters={view.filters}
            zone={undefined}
            width={width}
            height={height}
            attributes={attributes}
            detailsId={detailsId}
            openId={openId}
            onOpenIdChange={panels.changeOpenId}
            collapsed={view.collapsed}
            onCollapsedChange={view.setCollapsed}
            toolbar={
              <>
                <ServiceLegend
                  services={services}
                  hiddenServices={view.hiddenServices}
                  onToggleService={view.toggleService}
                  formatDuration={model.formatDuration}
                />
                <TraceMinimap model={model} zoom={zoom} onZoom={setZoom} />
              </>
            }
            highlighted={view.matched}
            {...(showPath ? { criticalPathIds: pathIds } : {})}
            {...(view.dimmed === undefined ? {} : { dimmed: view.dimmed })}
            zoom={zoom}
            onZoom={setZoom}
            header={false}
            {...(folded ? { fold: groups } : {})}
          />
        ) : null}
      </div>
      <p aria-live="polite" className="text-xs text-muted-foreground">
        {status}
      </p>
      {openSpan !== undefined ? (
        <SidePanel
          title={openSpan.operation || openSpan.id}
          description={kindLine(openSpan)}
          onClose={() => panels.changeOpenId(null)}
          initialFocus={panels.openedFrom}
        >
          <div id={detailsId}>
            <SpanDetails
              span={openSpan}
              model={model}
              searchLink={searchLink}
              traceLinks={{
                ds: datasource.uid,
                from: range.from,
                to: range.to,
              }}
              extra={
                <TraceLogsSection
                  traceUid={datasource.uid}
                  traceId={id}
                  span={openSpan}
                  trace={model}
                  all={all}
                  preview
                  onOpenTraceLogs={panels.openLogs}
                />
              }
            />
          </div>
        </SidePanel>
      ) : null}
      {panels.logsOpen ? (
        <SidePanel
          title="Logs for this trace"
          description={id.slice(0, 8)}
          onClose={panels.closeLogs}
          trigger={logsTrigger}
        >
          <TraceLogsSection
            traceUid={datasource.uid}
            traceId={id}
            trace={model}
            all={all}
            preview={false}
          />
        </SidePanel>
      ) : null}
    </div>
  )
}
