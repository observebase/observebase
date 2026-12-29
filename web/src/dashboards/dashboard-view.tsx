import { useCallback, useMemo, useRef, useState } from "react"
import { useRouteContext } from "@tanstack/react-router"

import { ActivityCard } from "@/activity/activity-card"
import { AnnotationActionsProvider } from "@/annotations/actions"
import { TraceHost } from "@/chat/run-panel/trace-host"
import { CanvasHostProvider } from "@/comments/canvas-host"
import {
  openThreadCount,
  openThreadsByPanel,
  useThreads,
} from "@/comments/thread-queries"
import { usePanelHealth } from "@/health/use-dashboard-health"
import { panelTitles } from "@/history/diff-groups"
import { useDocumentTitle } from "@/lib/document-title"
import { madeByBreadcrumb } from "@/lib/origin"
import { displayZone } from "@/lib/time"
import { cn } from "@/lib/utils"
import type { TextField } from "@/message-field/text-field"
import type { DashboardDraft } from "@/observebase/draft"
import { ActionProvider } from "@/panels/actions/action-context"
import { PanelHostContext } from "@/shell/side-panel"

import { useAddPanel } from "./add-panel-action"
import { CanvasTools } from "./canvas-tools"
import { DashboardBody } from "./dashboard-body"
import { DashboardFrame } from "./dashboard-frame"
import { DashboardHeader } from "./dashboard-header"
import { DashboardPanes } from "./dashboard-panes"
import { dashboardTools } from "./dashboard-tools"
import { DashboardTopRow } from "./dashboard-top-row"
import { useGridEditable } from "./edit/layout-store"
import { LayoutAnnouncer } from "./edit/panel-move-handle"
import { UnsavedBar } from "./edit/unsaved-bar"
import { useKioskMode } from "./kiosk/use-kiosk-mode"
import type { LiveStatus } from "./live/use-dashboard-events"
import { useFreshPanels } from "./new-panels"
import { usePanelLayoutActions } from "./panel-layout-actions"
import type { DashboardAccess } from "./permissions"
import { useExportStore } from "./print/export-store"
import { ExportView } from "./print/export-view"
import { useOpenProposals } from "./proposals-button"
import type { DashboardEnvelope } from "./queries"
import type { PendingChanges } from "./quick-change"
import {
  backFromSearch,
  useDashboardSearch,
  useSetDashboardSearch,
  type DashboardSearch,
} from "./search"
import { StatusChip } from "./status-chip"
import {
  useClosePanesForLayout,
  useDropMissingPanels,
} from "./use-address-cleanup"
import { useAnnotationItems } from "./use-annotation-items"
import { useChartCursor } from "./use-chart-cursor"
import { useDashboardCanvasHost } from "./use-dashboard-canvas-host"
import { useDashboardDialogs } from "./use-dashboard-dialogs"
import { useFlashedPanel } from "./use-flashed-panel"
import { useLinkedPanel } from "./use-linked-panel"
import { usePanelInputs } from "./use-panel-inputs"
import { usePanelRenderer } from "./use-panel-renderer"
import { useShownSpec, type ShownSpec } from "./use-shown-spec"
import { useSideCard } from "./use-side-card"
import { useViewMode, type ViewMode } from "./use-view-mode"
import { useViewShortcuts } from "./use-view-shortcuts"
import { ViewerNames } from "./viewer-names"
import { useViewsText } from "./views"

const noChanges: PendingChanges = []

function useOpenThreads(dashboardId: string) {
  const { threads } = useThreads(`dashboard:${dashboardId}`)
  const byPanel = useMemo(() => openThreadsByPanel(threads), [threads])
  const total = useMemo(() => openThreadCount(threads), [threads])
  return { byPanel, total }
}

function useViewCleanup(
  search: DashboardSearch,
  { removing, editing }: ShownSpec,
  { viewed, inspected }: ViewMode
) {
  useDropMissingPanels({
    view: !removing && search.viewPanel !== undefined && viewed === undefined,
    inspect:
      !removing &&
      search.inspect !== undefined &&
      inspected.panel === undefined,
  })
  useClosePanesForLayout(search, editing)
}

function hasStackedPane({ dock, inspected }: ViewMode): boolean {
  if (dock.cardView !== null && dock.cardStacked) return true
  return inspected.stacked && (dock.inspecting || dock.specShown)
}

export function DashboardView({
  dashboardId,
  envelope,
  changes = noChanges,
  access,
  latestVersion,
  liveStatus,
  draft = null,
}: {
  dashboardId: string
  envelope: DashboardEnvelope
  changes?: PendingChanges
  access: DashboardAccess
  latestVersion: number
  liveStatus: LiveStatus
  draft?: DashboardDraft | null
}) {
  const search = useDashboardSearch()
  const setSearch = useSetDashboardSearch()
  const { permissions, folder, can_annotate: canAnnotate } = access
  const { principal } = useRouteContext({ from: "/_authed" })
  const openThreads = useOpenThreads(dashboardId)
  const pinned = search.version !== undefined
  const shown = useShownSpec(dashboardId, envelope, changes, pinned)
  const { latest, editing, version, spec } = shown
  const gridBox = useRef<HTMLDivElement>(null)
  const gridEditable = useGridEditable(gridBox)
  const panelHealth = usePanelHealth(
    dashboardId,
    version,
    editing ? "finish the layout first" : null
  )
  const actionContext = useMemo(
    () => ({
      dashboardId,
      version,
      latestVersion,
      canRun: permissions.edit,
    }),
    [dashboardId, version, latestVersion, permissions.edit]
  )
  const inputs = usePanelInputs(dashboardId, version, spec, search)
  const { range, selections } = inputs

  useDocumentTitle(`${spec.title} - Observebase`)

  const freshPanels = useFreshPanels(
    latest.version,
    latest.spec,
    pinned || editing
  )
  const layoutActions = usePanelLayoutActions(dashboardId)
  const addPanel = useAddPanel(dashboardId, spec)
  const mode = useViewMode({
    dashboardId,
    search,
    shown,
    access,
    draft,
    gridEditable,
  })
  const { kiosk, editingPanel, dock } = mode
  const canvasHost = useDashboardCanvasHost(
    dashboardId,
    dock.cardView,
    permissions.comment,
    editing
  )
  const [panelHost, setPanelHost] = useState<HTMLDivElement | null>(null)
  const composerRef = useRef<TextField>(null)
  const { dialogs, editDetails, duplicate, deleteDashboard } =
    useDashboardDialogs({
      dashboardId,
      envelope,
      title: spec.title,
      latestVersion,
    })
  const viewsText = useViewsText(dashboardId)
  const exporting = useExportStore((state) => state.mode !== null)
  const { cursor, cursorSync, chooseCursorSync } = useChartCursor(spec, search)
  const { flashed, flashPanel } = useFlashedPanel()
  const { panelToFocus, clearLinkedPanel } = useLinkedPanel(
    dashboardId,
    spec,
    search
  )
  useViewCleanup(search, shown, mode)

  const closeView = useCallback(
    () => setSearch((state) => ({ ...state, viewPanel: undefined })),
    [setSearch]
  )
  const kioskMode = useKioskMode({
    dashboardId,
    folderId: folder.id,
    search,
    grid: gridBox,
  })
  useViewShortcuts({
    dashboardId,
    search,
    shown,
    mode,
    range,
    canComment: permissions.comment,
    closeView,
    kioskMode,
  })
  const { closeCard, toggleCard, toggleShare, editGuard } = useSideCard(
    search,
    { shown: dock.cardView !== null, stacked: dock.cardStacked }
  )
  const annotationItems = useAnnotationItems(dashboardId, canAnnotate)
  const openProposals = useOpenProposals(dashboardId)
  const renderPanel = usePanelRenderer({
    dashboardId,
    search,
    shown,
    inputs,
    mode,
    permissions,
    cursor,
    openByPanel: openThreads.byPanel,
    panelHealth,
    flashed,
    panelToFocus,
    onFocused: clearLinkedPanel,
    composerRef,
    layoutActions,
  })
  const annotationActions = {
    dashboardId,
    zone: displayZone(undefined, range.viewZone),
    panelTitle: (id: string) => panelTitles(latest.spec).get(id) ?? id,
    canEdit: canAnnotate && !kiosk,
    principal,
  }

  if (exporting) {
    return (
      <AnnotationActionsProvider {...annotationActions}>
        <ExportView
          spec={spec}
          folder={folder.title}
          version={version}
          from={range.from}
          to={range.to}
          states={inputs.states}
          selections={selections}
          values={inputs.values}
          actions={actionContext}
          renderPanel={(item, size) => renderPanel(item, size)}
        />
      </AnnotationActionsProvider>
    )
  }

  const madeBy = madeByBreadcrumb(envelope.dashboard.creator)
  const back = backFromSearch(search)
  const topRow = (
    <DashboardTopRow
      title={spec.title}
      folder={folder}
      madeBy={madeBy}
      views={viewsText}
      versionControl={
        <StatusChip
          dashboardId={dashboardId}
          version={version}
          latest={latestVersion}
          current={envelope.version}
          pinned={pinned}
          editing={editing}
          status={liveStatus}
          back={back}
        />
      }
      presence={<ViewerNames dashboardId={dashboardId} />}
      tools={dashboardTools({
        dashboardId,
        access,
        shown,
        mode,
        range,
        openCount: openThreads.total,
        sharing: search.share === true,
        onToggleCard: toggleCard,
        onToggleShare: toggleShare,
        openProposals,
        enterKiosk: kioskMode.enter,
        menu: {
          annotations: annotationItems,
          onAddPanel: addPanel,
          onEditDetails: editDetails,
          onDuplicate: duplicate,
          onDelete: deleteDashboard,
          cursorSync,
          onCursorSyncChange: chooseCursorSync,
        },
      })}
    />
  )
  const card =
    dock.mountedCard !== null ? (
      <ActivityCard
        view={dock.mountedCard}
        hidden={dock.cardView === null}
        dashboardId={dashboardId}
        apiId={envelope.dashboard.id}
        spec={shown.savedSpec}
        version={version}
        latestVersion={latestVersion}
        pinned={pinned}
        canEdit={mode.mayOpenEditor}
        folder={folder}
        canManage={permissions.manage}
        madeBy={madeBy}
        back={back}
        timeRange={range.chosen}
        selections={inputs.ready ? selections : null}
        composerRef={composerRef}
        guardRef={editGuard}
        onSelectPanel={flashPanel}
        onClose={closeCard}
      />
    ) : null
  const toolsShown = !kiosk && !editingPanel

  return (
    <PanelHostContext value={panelHost}>
      <TraceHost>
        <CanvasHostProvider value={canvasHost}>
          <AnnotationActionsProvider {...annotationActions}>
            <DashboardFrame
              title={spec.title}
              kiosk={kiosk}
              stacked={hasStackedPane(mode)}
            >
              <div className="@container/dash flex min-h-0 min-w-0 flex-[1_1_560px] flex-col">
                <DashboardHeader
                  dashboardId={dashboardId}
                  shown={shown}
                  inputs={inputs}
                  mode={mode}
                  draft={draft}
                  latestVersion={latestVersion}
                  topRow={topRow}
                />
                <LayoutAnnouncer />
                <main
                  ref={gridBox}
                  data-export-pane=""
                  className={cn(
                    "min-h-0 flex-1 overflow-auto pt-1 pr-2.5 pb-2.5 pl-4",
                    permissions.comment && toolsShown && "pb-16 narrow:pb-2.5"
                  )}
                >
                  <ActionProvider value={actionContext}>
                    <DashboardBody
                      dashboardId={dashboardId}
                      shown={shown}
                      inputs={inputs}
                      mode={mode}
                      mayEdit={permissions.edit}
                      freshPanels={freshPanels}
                      onAddPanel={addPanel}
                      onCloseView={closeView}
                      renderPanel={renderPanel}
                    />
                  </ActionProvider>
                </main>
                {toolsShown ? (
                  <CanvasTools permissions={permissions} idle={!editing} />
                ) : null}
              </div>
              <DashboardPanes
                dashboardId={dashboardId}
                search={search}
                shown={shown}
                inputs={inputs}
                mode={mode}
                card={card}
                hostRef={setPanelHost}
              />
              <UnsavedBar dashboardId={dashboardId} />
              {dialogs}
            </DashboardFrame>
          </AnnotationActionsProvider>
        </CanvasHostProvider>
      </TraceHost>
    </PanelHostContext>
  )
}
