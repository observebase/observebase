import {
  memo,
  useCallback,
  useEffect,
  useId,
  useMemo,
  useState,
  type PointerEvent,
  type RefObject,
} from "react"
import { toast } from "sonner"

import { annotationsFor } from "@/annotations/markers"
import { useDashboardAnnotations, type Annotation } from "@/annotations/queries"
import type { Selections } from "@/api/keys"
import { useCanvasSurface } from "@/comments/canvas-composer"
import { blockSurfaceId, PanelZoneProvider } from "@/comments/canvas-host"
import { PanelCommentBadge } from "@/comments/panel-comment-badge"
import { useDatasourceName } from "@/datasources/queries"
import { PanelHealthBadge } from "@/health/panel-health-badge"
import type { PanelHealth } from "@/health/use-dashboard-health"
import type { InspectTarget } from "@/inspect/inspect-pane"
import { savePanelPng } from "@/inspect/png"
import { displayZone } from "@/lib/time"
import { cn } from "@/lib/utils"
import type { TextFieldRef } from "@/message-field/text-field"
import { blockVariables } from "@/observations/panel-input"
import { isRenderable, preloadRenderer } from "@/panels"
import {
  AnchorLayoutProvider,
  createAnchorLayoutStore,
} from "@/panels/anchor-layout"
import { panelLinks } from "@/panels/field-config"
import { linkScopeFor } from "@/panels/panel-body"
import type { SharedCursor } from "@/panels/shared-cursor"
import { useHoveredPanel } from "@/shortcuts/hovered-panel"
import {
  isDataPanel,
  panelTitle,
  type DataPanel,
  type LayoutPanel,
  type Variable,
} from "@/spec"

import {
  PanelPins,
  PanelPointerLayers,
  usePanelCanvas,
  type PanelPlace,
} from "./panel-canvas-layers"
import { panelBodySize, PanelChrome, showsNoticeRow } from "./panel-chrome"
import { panelDatasourceUids } from "./panel-datasources"
import type { PanelLayoutActions } from "./panel-layout-actions"
import { PanelMenu, type BlockMenuHost } from "./panel-menu"
import { panelNotice } from "./panel-notice"
import { stateScope, type PanelSource } from "./panel-source"
import { PanelToolbar } from "./panel-toolbar"
import { PreparedPanelBody } from "./prepared-panel-body"
import { useAnnotationTagFilter, useSetDashboardSearch } from "./search"
import { useSelectionStore } from "./selection-store"
import { seriesCapLabel } from "./series-cap"
import { UnverifiedLabel } from "./unverified-label"
import { useInView } from "./use-in-view"
import { maxDataPointsFor, usePanelData } from "./use-panel-data"
import { usePanelElements } from "./use-panel-elements"
import {
  useCsvDownload,
  useFramePreparer,
  usePublishedInspection,
} from "./use-panel-inspection"
import {
  panelErrorOf,
  useBlockedError,
  usePanelState,
  usePreparedPanel,
} from "./use-prepared-panel"

function focusPanel(root: HTMLElement | null) {
  const article = root?.querySelector<HTMLElement>("article")
  if (!article) return
  article.tabIndex = -1
  article.scrollIntoView({ block: "center", behavior: "auto" })
  article.focus({ preventScroll: true })
}

const interactiveTarget =
  'button, a, input, select, textarea, [role="menuitem"], [role="toolbar"]'

type PanelContainerProps = {
  dashboardId?: string | undefined
  source: PanelSource
  cursor: SharedCursor
  panel: LayoutPanel
  reused: DataPanel | undefined
  variables: readonly Variable[]
  title: string
  repeatOf: string | undefined
  width: number
  height: number
  from: string | undefined
  to: string | undefined
  timezone: string | undefined
  rangeFrom: string
  rangeTo: string
  selections: Selections
  selectionsReady: boolean
  blockedBy: string | undefined
  onRetryBlocked: () => void
  refreshMs: number | null
  mixedDatasources: boolean
  editable: boolean
  arrangeable?: boolean | undefined
  layoutSession: boolean
  openComments: number
  unverifiedReason: string | undefined
  health?: PanelHealth | undefined
  highlighted: boolean
  selected?: boolean | undefined
  editingPanel: boolean
  canComment: boolean
  canEdit: boolean
  onCanvas?: boolean | undefined
  canPropose: boolean
  onToggleResponsive?: ((panel: LayoutPanel) => void) | undefined
  layoutActions?: PanelLayoutActions | undefined
  focusOnRender: boolean
  onFocused: () => void
  composerRef: TextFieldRef
  annotations?: readonly Annotation[] | undefined
  viewing?: boolean | undefined
  inspected?: boolean | undefined
  onInspectTarget?: ((target: InspectTarget | null) => void) | undefined
  blockMenu?: BlockMenuHost | undefined
  onPinRange?: ((fromMs: number, toMs: number) => void) | undefined
}

type PreparedPanel = ReturnType<typeof usePreparedPanel>
type PanelQueryResult = ReturnType<typeof usePanelData>

function useShownAnnotations(
  {
    source,
    rangeFrom,
    rangeTo,
    timezone,
    refreshMs,
    annotations: given,
  }: PanelContainerProps,
  panelId: string
) {
  const fetched = useDashboardAnnotations({
    source,
    from: rangeFrom,
    to: rangeTo,
    timezone,
    refreshMs,
  })
  const tags = useAnnotationTagFilter()
  const all = given ?? fetched
  return useMemo(
    () => annotationsFor(all ?? [], panelId, tags),
    [all, panelId, tags]
  )
}

function useShownLinks(
  { dataPanel, fields }: PreparedPanel,
  { selections, rangeFrom, rangeTo }: PanelContainerProps,
  meta: NonNullable<PanelQueryResult["data"]>["meta"] | undefined
) {
  return useMemo(
    () =>
      dataPanel && fields
        ? panelLinks(
            dataPanel,
            linkScopeFor({
              vars: selections,
              from: rangeFrom,
              to: rangeTo,
              fields,
              meta,
            })
          )
        : [],
    [dataPanel, fields, selections, rangeFrom, rangeTo, meta]
  )
}

function useTimeRangeSelect(
  sourceKind: PanelSource["kind"],
  onPinRange: PanelContainerProps["onPinRange"]
) {
  const setSearch = useSetDashboardSearch()
  return useCallback(
    (fromMs: number, toMs: number) => {
      if (sourceKind === "block") onPinRange?.(fromMs, toMs)
      if (sourceKind !== "version" && sourceKind !== "public") return
      setSearch((state) => ({
        ...state,
        from: String(Math.round(fromMs)),
        to: String(Math.round(toMs)),
      }))
    },
    [setSearch, sourceKind, onPinRange]
  )
}

function useHoverReport(ownerId: string, copy: boolean) {
  const onPointerEnter = useCallback(
    () => useHoveredPanel.getState().enter(ownerId, copy),
    [ownerId, copy]
  )
  const onPointerLeave = useCallback(
    () => useHoveredPanel.getState().leave(ownerId),
    [ownerId]
  )
  useEffect(() => () => useHoveredPanel.getState().leave(ownerId), [ownerId])
  return { onPointerEnter, onPointerLeave }
}

function useSavePng(bodyRef: RefObject<HTMLDivElement | null>, title: string) {
  return useCallback(() => {
    const element = bodyRef.current
    if (!element) return
    savePanelPng(element, title).catch(() =>
      toast.error("Could not save the panel as PNG")
    )
  }, [bodyRef, title])
}

function useExecutedQueries({ data, isPlaceholderData }: PanelQueryResult) {
  return useMemo(() => {
    const ran = data?.meta.queries
    return (queryRef: string) =>
      isPlaceholderData
        ? undefined
        : ran?.find((entry) => entry.ref === queryRef)?.executed
  }, [data, isPlaceholderData])
}

function useSelectPanel(dashboardId: string | undefined, panelId: string) {
  return useMemo(
    () =>
      dashboardId === undefined
        ? undefined
        : () => useSelectionStore.getState().select(dashboardId, panelId),
    [dashboardId, panelId]
  )
}

function pressesPanelFrame({ button, target }: PointerEvent): boolean {
  if (button !== 0 || !(target instanceof Element)) return false
  const pressesTitle = target.closest("[data-panel-title]") !== null
  if (!pressesTitle && target.closest(interactiveTarget)) return false
  return !target.closest("[data-panel-body]")
}

function layoutMenuOf(
  { layoutSession, onToggleResponsive, layoutActions }: PanelContainerProps,
  panel: LayoutPanel
) {
  if (layoutSession) return {}
  return {
    layoutActions,
    onToggleResponsive: onToggleResponsive && (() => onToggleResponsive(panel)),
  }
}

function ownerOf(source: PanelSource, panel: LayoutPanel, mountId: string) {
  return source.kind === "block"
    ? { ownerId: source.blockId, surfaceId: blockSurfaceId(source.blockId) }
    : { ownerId: panel.id, surfaceId: mountId }
}

function PanelBadges({
  panel,
  unverifiedReason,
  health,
  openComments,
  layoutSession,
}: Pick<
  PanelContainerProps,
  "panel" | "unverifiedReason" | "health" | "openComments" | "layoutSession"
>) {
  const title = panelTitle(panel)
  return (
    <>
      {unverifiedReason ? (
        <UnverifiedLabel title={title} reason={unverifiedReason} />
      ) : null}
      {health ? <PanelHealthBadge title={title} {...health} /> : null}
      <PanelCommentBadge
        panelId={panel.id}
        title={title}
        count={openComments}
        disabled={layoutSession}
      />
    </>
  )
}

function useDatasourceLabel(
  { mixedDatasources, selections }: PanelContainerProps,
  requested: LayoutPanel
): string | undefined {
  const datasourceName = useDatasourceName()
  return mixedDatasources
    ? panelDatasourceUids(requested, selections).map(datasourceName).join(", ")
    : undefined
}

export const PanelContainer = memo(function PanelContainer(
  props: PanelContainerProps
) {
  const {
    source,
    variables,
    repeatOf,
    width,
    height,
    from,
    to,
    timezone,
    rangeFrom,
    rangeTo,
    selections,
    blockedBy,
    refreshMs,
    arrangeable = false,
    layoutSession,
    canComment,
    canEdit,
    canPropose,
    focusOnRender,
    onFocused,
    viewing = false,
    inspected = false,
    selected = false,
  } = props
  const prepared = usePreparedPanel(props)
  const { panel, dataPanel } = prepared
  const { panelRef, bodyRef, surfaceRef, attachPanel, attachSurface } =
    usePanelElements()
  const mountId = useId()
  const [layoutStore] = useState(createAnchorLayoutStore)
  const { seen, inView } = useInView(panelRef)
  const [tableView, setTableView] = useState(false)
  const observationVariables = useMemo(
    () =>
      isDataPanel(panel) ? blockVariables(panel, variables, selections) : [],
    [panel, variables, selections]
  )
  const supported = isRenderable(panel.type)

  useEffect(() => {
    if (seen) preloadRenderer(panel.type)
  }, [seen, panel.type])

  useEffect(() => {
    if (!focusOnRender) return
    focusPanel(panelRef.current)
    onFocused()
  }, [focusOnRender, onFocused, panelRef])

  const requested = dataPanel ?? panel
  const bodyWidth = panelBodySize(Math.floor(width), Math.floor(height)).width
  const maxDataPoints = maxDataPointsFor(requested, bodyWidth)
  const query = usePanelData({
    source,
    panel: requested,
    from,
    to,
    timezone,
    vars: selections,
    maxDataPoints,
    refreshMs,
    enabled:
      dataPanel !== undefined &&
      supported &&
      (seen || inspected) &&
      props.selectionsReady,
    inView,
  })
  const annotations = useShownAnnotations(props, panel.id)
  const prepare = useFramePreparer(prepared, selections)
  usePublishedInspection({
    inspected,
    onInspectTarget: props.onInspectTarget,
    prepared,
    request: { source, from, to, timezone, selections, maxDataPoints },
    query,
    prepare,
    bodyRef,
  })
  const links = useShownLinks(prepared, props, query.data?.meta)
  const onTimeRangeSelect = useTimeRangeSelect(source.kind, props.onPinRange)
  const state = usePanelState(prepared, query, {
    supported,
    blockedBy,
    selections,
  })
  const notice = panelNotice(
    query,
    query.data?.meta.unapplied_filters,
    dataPanel?.timezone,
    timezone
  )
  const bodyHeight = panelBodySize(
    Math.floor(width),
    Math.floor(height),
    showsNoticeRow(state, notice)
  ).height
  const body = useMemo(
    () => ({ width: bodyWidth, height: bodyHeight }),
    [bodyWidth, bodyHeight]
  )
  const blockedError = useBlockedError(blockedBy)

  const place: PanelPlace = {
    ...ownerOf(source, panel, mountId),
    panelTitle: panelTitle(panel),
    copy: repeatOf !== undefined,
    body,
  }
  const hover = useHoverReport(place.ownerId, place.copy)
  const permissions = useMemo(
    () => ({ comment: canComment, edit: canEdit, propose: canPropose }),
    [canComment, canEdit, canPropose]
  )
  const selectPanel = useSelectPanel(props.dashboardId, panel.id)
  const canvas = usePanelCanvas(panel, props.onCanvas === true, canComment)
  const { pointing } = canvas
  const surface = useCanvasSurface(layoutStore)
  const shownRange = useMemo(
    () => ({ from: rangeFrom, to: rangeTo }),
    [rangeFrom, rangeTo]
  )
  const datasourceLabel = useDatasourceLabel(props, requested)
  const onDownloadCsv = useCsvDownload(prepared, query, prepare)
  const onSavePng = useSavePng(bodyRef, place.panelTitle)
  const executed = useExecutedQueries(query)

  const menu = {
    panel,
    range: shownRange,
    selections,
    tableView,
    onToggleTableView: () => setTableView((current) => !current),
    idle: !layoutSession,
    viewing,
    onCanvas: canvas.canvas !== null,
    ownerId: place.ownerId,
    onDownloadCsv,
    onSavePng,
    downloadsReady: state === "ready",
    canComment,
    canEdit,
    canPropose,
    ...layoutMenuOf(props, panel),
    composerRef: props.composerRef,
    observationVariables,
    block: props.blockMenu,
    executed,
  }

  return (
    <PanelZoneProvider value={displayZone(dataPanel?.timezone, timezone)}>
      <div
        ref={attachPanel}
        className={cn(
          "relative size-full",
          pointing === "comment" &&
            "cursor-canvas-comment **:cursor-canvas-comment",
          pointing === "ask" && "cursor-canvas-ask **:cursor-canvas-ask"
        )}
        {...hover}
        onPointerDownCapture={(event) => {
          if (viewing || pointing !== "select") return
          if (pressesPanelFrame(event)) selectPanel?.()
        }}
      >
        <PanelChrome
          panel={panel}
          state={state}
          error={panelErrorOf(query, blockedError)}
          refreshing={query.isFetching && query.data !== undefined}
          notice={notice}
          onRetry={() =>
            blockedError ? props.onRetryBlocked() : void query.refetch()
          }
          dragHandle={props.editable}
          arrangeable={arrangeable}
          grabbable={arrangeable && canvas.selectTool}
          highlighted={props.highlighted}
          selected={selected}
          onSelect={viewing ? undefined : selectPanel}
          editing={props.editingPanel}
          repeatOf={repeatOf}
          datasourceLabel={datasourceLabel}
          seriesCap={seriesCapLabel(query.data?.meta)}
          links={links}
          badge={
            <PanelBadges
              panel={panel}
              unverifiedReason={props.unverifiedReason}
              health={props.health}
              openComments={props.openComments}
              layoutSession={layoutSession}
            />
          }
          menu={<PanelMenu {...menu} inToolbar={false} />}
        >
          <AnchorLayoutProvider value={layoutStore}>
            <div
              ref={attachSurface}
              data-canvas-surface=""
              className="relative size-full"
            >
              <div ref={bodyRef} className="size-full">
                <PreparedPanelBody
                  prepared={prepared}
                  data={query.data}
                  width={body.width}
                  height={body.height}
                  stateScope={stateScope(source)}
                  cursor={props.cursor}
                  onTimeRangeSelect={onTimeRangeSelect}
                  vars={selections}
                  timezone={timezone}
                  from={rangeFrom}
                  to={rangeTo}
                  asTable={tableView}
                  annotations={annotations}
                />
              </div>
              <PanelPins
                canvas={canvas.canvas}
                place={place}
                surface={surface}
                state={state}
                tableView={tableView}
              />
            </div>
          </AnchorLayoutProvider>
        </PanelChrome>
        <PanelPointerLayers
          canvas={canvas}
          place={place}
          containerRef={panelRef}
          surfaceRef={surfaceRef}
          store={layoutStore}
          shownRange={shownRange}
          wholePanel={tableView && panel.type !== "table"}
        />
        {selected && !viewing ? (
          <PanelToolbar
            panel={panel}
            permissions={permissions}
            from={rangeFrom}
            to={rangeTo}
            idle={!layoutSession}
            onCanvas={canvas.canvas !== null}
            menu={<PanelMenu {...menu} inToolbar />}
            observationVariables={observationVariables}
          />
        ) : null}
      </div>
    </PanelZoneProvider>
  )
})
