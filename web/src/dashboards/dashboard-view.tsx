import { useCallback, useMemo, useRef, useState } from "react"
import { useQueryClient } from "@tanstack/react-query"
import { useRouteContext } from "@tanstack/react-router"

import { ActivityCard } from "@/activity/activity-card"
import { AnnotationActionsProvider } from "@/annotations/actions"
import { dashboardKeys } from "@/api/keys"
import { panelTitles } from "@/history/diff-groups"
import { usePanelHealth } from "@/health/use-dashboard-health"
import { displayZone, maxRangeDays } from "@/lib/time"
import { useDocumentTitle } from "@/lib/document-title"
import { madeByBreadcrumb } from "@/lib/origin"
import { cn } from "@/lib/utils"
import { ActionProvider } from "@/panels/actions/action-context"
import { PinItem, PinToggle } from "@/pins/pin-toggle"
import { ShareItem, ShareToggle } from "@/share/share-pane"
import { InboxPanel } from "@/inbox/inbox-panel"
import { TraceHost } from "@/chat/run-panel/trace-host"
import { PanelHostContext } from "@/shell/side-panel"
import { ShortcutsHost } from "@/shortcuts/shortcuts-dialog"
import { useShortcutsStore } from "@/shortcuts/shortcuts-store"
import { useDashboardShortcuts } from "@/shortcuts/use-dashboard-shortcuts"
import { allPanels, isDataPanel, panelTitle, sourcePanelOf } from "@/spec"

import { ActivityToggle } from "./activity-toggle"
import { ViewerNames } from "./viewer-names"
import { CanvasTools, useCanvasTool } from "./canvas-tools"
import { CanvasHostProvider } from "@/comments/canvas-host"
import {
  openThreadCount,
  openThreadsByPanel,
  useThreads,
} from "@/comments/thread-queries"
import { takesCanvasComments } from "./comment-key"
import { DashboardGrid, type PanelItem } from "./dashboard-grid"
import { DashboardLinks } from "./dashboard-links"
import { DashboardFrame } from "./dashboard-frame"
import { DashboardTopRow, ToolDivider, type Tool } from "./dashboard-top-row"
import { DraftBar, DraftGrid } from "./draft-bar"
import { duplicateBlockReason } from "./duplicate"
import { detailsBlockReason } from "./edit/details"
import {
  findMoreMenuButton,
  useGridEditable,
  useLayoutStore,
} from "./edit/layout-store"
import { LayoutAnnouncer } from "./edit/panel-move-handle"
import { UnsavedBar } from "./edit/unsaved-bar"
import type { LiveStatus } from "./live/use-dashboard-events"
import { downloadSpec } from "./export-spec"
import { requestFullscreen } from "./kiosk/use-kiosk-fullscreen"
import { useKioskMode } from "./kiosk/use-kiosk-mode"
import { MoreMenu } from "./more-menu"
import { useFreshPanels } from "./new-panels"
import { PanelContainer } from "./panel-container"
import {
  ProposalsButton,
  ProposalsItem,
  useOpenProposals,
} from "./proposals-button"
import { layoutPanelOf } from "./panel-lookup"
import { contentChange, type DashboardAccess } from "./permissions"
import type { DashboardDraft } from "@/observebase/draft"
import type { TextField } from "@/message-field/text-field"
import type { DashboardEnvelope } from "./queries"
import { useAddPanel } from "./add-panel-action"
import { isBlankDashboard } from "./blank-dashboard"
import { NoPanels } from "./no-panels"
import { layoutPendingReason } from "./edit/details"
import { SpecJsonPane } from "./spec-json/spec-json-pane"
import { usePanelLayoutActions } from "./panel-layout-actions"
import { withChanges, type PendingChanges } from "./quick-change"
import { PublishedInspectPane } from "./published-inspect-pane"
import { useSelectionStore } from "./selection-store"
import {
  backFromSearch,
  useDashboardSearch,
  useSetDashboardSearch,
} from "./search"
import { timeTools } from "./time-tools"
import { unverifiedReasons } from "./unverified"
import {
  useClosePanesForLayout,
  useDropMissingPanels,
} from "./use-address-cleanup"
import { useAnnotationItems } from "./use-annotation-items"
import { useChartCursor } from "./use-chart-cursor"
import { useConversationShortcuts } from "./use-conversation-shortcuts"
import { useDashboardCanvasHost } from "./use-dashboard-canvas-host"
import { useDashboardDialogs } from "./use-dashboard-dialogs"
import { useDock } from "./use-dock"
import { useDraftView } from "./use-draft-view"
import { useFlashedPanel } from "./use-flashed-panel"
import { useInspectedPanel } from "./use-inspected-panel"
import { useLinkedPanel } from "./use-linked-panel"
import { usePanelInputs } from "./use-panel-inputs"
import { usePanelShortcuts } from "./use-panel-shortcuts"
import { useShownSelection } from "./use-shown-selection"
import { useOpenLayoutSession, useShownVersion } from "./use-shown-version"
import { useSideCard } from "./use-side-card"
import { useTimeShortcuts } from "./use-time-shortcuts"
import { ViewedPanel, type Size } from "./viewed-panel"
import { VariablesBar } from "./variables-bar"
import { ExportView } from "./print/export-view"
import { useExportStore } from "./print/export-store"
import { StatusChip } from "./status-chip"
import { useViewsText } from "./views"

const noChanges: PendingChanges = []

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
  const {
    permissions,
    provisioned,
    can_delete: canDelete,
    can_annotate: canAnnotate,
  } = access
  const { principal } = useRouteContext({ from: "/_authed" })
  const content = contentChange(permissions, provisioned)
  const { threads } = useThreads(`dashboard:${dashboardId}`)
  const openByPanel = useMemo(() => openThreadsByPanel(threads), [threads])
  const openTotal = useMemo(() => openThreadCount(threads), [threads])
  const {
    latest: { version: envelopeVersion, spec: envelopeSpec },
    session,
    editing,
    version,
    savedSpec,
  } = useShownVersion(dashboardId, envelope, search.version !== undefined)
  const setLayout = useLayoutStore((state) => state.setLayout)
  const gridBox = useRef<HTMLDivElement>(null)
  const gridEditable = useGridEditable(gridBox)
  const spec = useMemo(
    () => withChanges(savedSpec, changes),
    [savedSpec, changes]
  )
  const removing = allPanels(spec).length < allPanels(savedSpec).length
  const unverified = useMemo(
    () =>
      unverifiedReasons(envelope.version.unverified, envelopeVersion, version),
    [envelope.version.unverified, envelopeVersion, version]
  )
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
  const {
    range,
    source,
    variables,
    states,
    selections,
    values,
    ready,
    select,
    mixedDatasources,
    blockedBy,
    onRetryBlocked,
  } = usePanelInputs(dashboardId, version, spec, search)
  const {
    from: effectiveFrom,
    to: effectiveTo,
    viewZone,
    timeOptions,
    refreshMs,
  } = range

  useDocumentTitle(`${spec.title} - Observebase`)

  const pinned = search.version !== undefined
  const freshPanels = useFreshPanels(
    envelopeVersion,
    envelopeSpec,
    pinned || editing
  )
  const layoutActions = usePanelLayoutActions(dashboardId)
  const { toggleResponsive } = layoutActions
  const addPanel = useAddPanel(dashboardId, spec)
  const kiosk = search.kiosk === true
  const [draftView, setDraftView] = useDraftView(draft)
  const draftTitles = useMemo(() => panelTitles(envelopeSpec), [envelopeSpec])
  const draftShown =
    draft !== null && draftView === "unsaved" && !editing && !kiosk
  const viewed = draftShown ? undefined : layoutPanelOf(spec, search.viewPanel)
  const {
    panel: inspectPanel,
    wide: inspectWide,
    stacked: inspectStacked,
    targets: inspectTargets,
    publishTarget: publishInspectTarget,
    close: closeInspect,
  } = useInspectedPanel(dashboardId, spec, search.inspect)
  const panelInUrl = search.edit !== undefined && search.panel !== undefined
  const mayOpenEditor = content !== "none"
  const editingPanel = mayOpenEditor && panelInUrl
  const detailsBlockedBy = detailsBlockReason({
    pinned,
    editingLayout: editing,
    editingPanel,
  })
  const arranging =
    permissions.edit &&
    search.version === undefined &&
    !removing &&
    gridEditable &&
    viewed === undefined &&
    !panelInUrl &&
    !kiosk
  useOpenLayoutSession(arranging, dashboardId, envelopeVersion, envelopeSpec)
  const selection = useShownSelection(dashboardId, spec, search.version)
  const selectedId = !kiosk && viewed === undefined ? selection : null
  const layout =
    (arranging && selectedId !== null) || editing ? session?.layout : undefined
  const tool = useCanvasTool((state) => state.tool)
  const pressArranges = arranging && (tool === "select" || editing)
  const toolsShown = permissions.comment
  const {
    inspecting,
    specOpen,
    specShown,
    openSpec,
    closeSpec,
    cardView,
    mountedCard,
    cardStacked,
  } = useDock(search, {
    layoutEditing: editing,
    inspectable: inspectPanel !== undefined,
    editingPanel,
    selected: selection !== null,
    selectionArranges: selectedId !== null && pressArranges,
  })
  const cardVisible = cardView !== null
  const canvasHost = useDashboardCanvasHost(
    dashboardId,
    cardView,
    permissions.comment,
    editing
  )
  const [panelHost, setPanelHost] = useState<HTMLDivElement | null>(null)
  const setShortcutsOpen = useShortcutsStore((state) => state.setOpen)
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
  const queryClient = useQueryClient()
  const { cursor, cursorSync, chooseCursorSync } = useChartCursor(spec, search)
  const { flashed, flashPanel } = useFlashedPanel()
  const { panelToFocus, clearLinkedPanel } = useLinkedPanel(
    dashboardId,
    spec,
    search
  )

  useDropMissingPanels({
    view: !removing && search.viewPanel !== undefined && viewed === undefined,
    inspect:
      !removing && search.inspect !== undefined && inspectPanel === undefined,
  })
  useClosePanesForLayout(search, editing)

  const closeView = useCallback(
    () => setSearch((state) => ({ ...state, viewPanel: undefined })),
    [setSearch]
  )

  const {
    offerFullscreen,
    enter: enterKiosk,
    leave: leaveKiosk,
  } = useKioskMode({
    dashboardId,
    folderId: access.folder.id,
    search,
    grid: gridBox,
  })

  const closeShortcut = inspecting
    ? closeInspect
    : viewed !== undefined
      ? closeView
      : kiosk
        ? leaveKiosk
        : tool !== "select"
          ? () => useCanvasTool.getState().leave("select")
          : selectedId !== null
            ? () => useSelectionStore.getState().clear()
            : undefined
  useConversationShortcuts({
    spec,
    canComment: permissions.comment,
    editing,
    onCanvas: ({ id, copy }) =>
      takesCanvasComments({
        canComment: permissions.comment,
        onTv: kiosk,
        viewing: viewed !== undefined,
        editingPanel: editingPanel && id === search.panel,
        copy,
      }),
  })
  usePanelShortcuts({
    spec,
    search,
    editing,
    mayEdit: mayOpenEditor,
    closeView: viewed === undefined ? null : closeView,
    closeInspect,
  })
  useTimeShortcuts(range)
  useDashboardShortcuts({
    ...(closeShortcut === undefined ? {} : { close: closeShortcut }),
    refresh: () =>
      void queryClient.invalidateQueries({
        queryKey: dashboardKeys.panels(dashboardId, version),
      }),
    ...(kiosk ? {} : { tvMode: () => enterKiosk() }),
    ...(offerFullscreen ? { fullscreen: requestFullscreen } : {}),
    help: () => setShortcutsOpen(true),
  })

  const { closeCard, toggleCard, toggleShare, editGuard } = useSideCard(
    search,
    { shown: cardVisible, stacked: cardStacked }
  )

  const annotationPanelTitle = (id: string) =>
    panelTitles(envelopeSpec).get(id) ?? id
  const annotationItems = useAnnotationItems(dashboardId, canAnnotate)
  const openProposals = useOpenProposals(dashboardId)
  const share = {
    disabled: editing,
    disabledReason: layoutPendingReason,
    onToggle: toggleShare,
  }
  const tools: Tool[] = [
    ...timeTools({
      dashboardId,
      spec,
      version,
      range,
      defaultRange:
        permissions.edit && detailsBlockedBy === null
          ? { spec: envelopeSpec, version: envelopeVersion }
          : null,
    }),
    { key: "time-divider", row: <ToolDivider /> },
    {
      key: "share",
      row: (
        <ShareToggle {...share} pressed={search.share === true && !editing} />
      ),
      menu: <ShareItem {...share} />,
    },
    {
      key: "activity",
      row: (
        <ActivityToggle
          pressed={cardVisible}
          openCount={openTotal}
          disabled={editing}
          disabledReason={layoutPendingReason}
          onToggle={toggleCard}
        />
      ),
    },
    ...(openProposals === null
      ? []
      : [
          {
            key: "proposals",
            row: <ProposalsButton open={openProposals} />,
            menu: <ProposalsItem open={openProposals} />,
          } satisfies Tool,
        ]),
    {
      key: "pin",
      row: <PinToggle dashboardId={dashboardId} />,
      menu: <PinItem dashboardId={dashboardId} />,
    },
    {
      key: "more",
      row: (
        <MoreMenu
          dashboardId={dashboardId}
          annotations={annotationItems}
          mayEdit={permissions.edit}
          mayDelete={canDelete}
          detailsBlockedBy={detailsBlockedBy}
          duplicateBlockedBy={duplicateBlockReason({
            pinned,
            editingLayout: editing,
          })}
          deleteBlockedBy={editing ? "finish the layout first" : null}
          exportBlockedBy={editing ? "finish the layout first" : null}
          onEditDetails={editDetails}
          onAddPanel={addPanel}
          onEditJson={openSpec}
          onDuplicate={duplicate}
          onDelete={deleteDashboard}
          onExport={() => downloadSpec(savedSpec, savedSpec.title, version)}
          onTvMode={() => enterKiosk()}
          onTvModeFolder={
            access.folder.personal ? null : () => enterKiosk("folder")
          }
          cursorSync={cursorSync}
          onCursorSyncChange={chooseCursorSync}
        />
      ),
    },
  ]

  const shownInspectedId = inspecting ? inspectPanel?.id : undefined
  const renderPanel = useCallback(
    (item: PanelItem, size: Size, viewing = false) => (
      <PanelContainer
        dashboardId={dashboardId}
        source={source}
        cursor={cursor}
        panel={item.panel}
        reused={
          isDataPanel(item.panel) ? sourcePanelOf(spec, item.panel) : undefined
        }
        variables={variables}
        title={item.title}
        repeatOf={item.key === item.panel.id ? undefined : item.panel.id}
        width={size.width}
        height={size.height}
        from={search.from}
        to={search.to}
        timezone={viewZone}
        rangeFrom={effectiveFrom}
        rangeTo={effectiveTo}
        selections={item.selections}
        selectionsReady={ready}
        blockedBy={blockedBy}
        onRetryBlocked={onRetryBlocked}
        refreshMs={refreshMs}
        mixedDatasources={mixedDatasources}
        editable={
          pressArranges &&
          layout !== undefined &&
          item.first &&
          item.panel.id === selectedId
        }
        arrangeable={arranging && item.first}
        layoutSession={editing}
        openComments={item.first ? (openByPanel.get(item.panel.id) ?? 0) : 0}
        unverifiedReason={unverified.panels.get(item.panel.id)}
        health={
          item.first && !unverified.panels.has(item.panel.id)
            ? panelHealth.get(item.panel.id)
            : undefined
        }
        highlighted={
          item.panel.id === search.panel || item.panel.id === flashed
        }
        selected={item.first && !viewing && item.panel.id === selectedId}
        editingPanel={
          editingPanel && item.first && item.panel.id === search.panel
        }
        canComment={permissions.comment}
        canEdit={permissions.edit}
        onCanvas={takesCanvasComments({
          canComment: permissions.comment,
          onTv: kiosk,
          viewing,
          editingPanel: editingPanel && item.panel.id === search.panel,
          copy: item.key !== item.panel.id,
        })}
        canPropose={content === "propose"}
        onToggleResponsive={
          permissions.edit && !editing && !pinned ? toggleResponsive : undefined
        }
        layoutActions={
          permissions.edit && !editing && !pinned ? layoutActions : undefined
        }
        focusOnRender={item.first && item.panel.id === panelToFocus}
        onFocused={clearLinkedPanel}
        composerRef={composerRef}
        viewing={viewing}
        inspected={item.first && item.panel.id === shownInspectedId}
        onInspectTarget={publishInspectTarget}
      />
    ),
    [
      arranging,
      blockedBy,
      clearLinkedPanel,
      content,
      cursor,
      dashboardId,
      editing,
      editingPanel,
      effectiveFrom,
      effectiveTo,
      flashed,
      kiosk,
      layout,
      layoutActions,
      mixedDatasources,
      onRetryBlocked,
      openByPanel,
      panelHealth,
      panelToFocus,
      permissions.comment,
      permissions.edit,
      pinned,
      pressArranges,
      publishInspectTarget,
      ready,
      refreshMs,
      search.from,
      search.panel,
      search.to,
      selectedId,
      shownInspectedId,
      source,
      spec,
      toggleResponsive,
      unverified,
      variables,
      viewZone,
    ]
  )

  const annotationActions = {
    dashboardId,
    zone: displayZone(undefined, viewZone),
    panelTitle: annotationPanelTitle,
    canEdit: canAnnotate && !kiosk,
    principal,
  }

  if (exporting) {
    return (
      <AnnotationActionsProvider {...annotationActions}>
        <ExportView
          spec={spec}
          folder={access.folder.title}
          version={version}
          from={effectiveFrom}
          to={effectiveTo}
          states={states}
          selections={selections}
          values={values}
          actions={actionContext}
          renderPanel={(item, size) => renderPanel(item, size)}
        />
      </AnnotationActionsProvider>
    )
  }

  return (
    <PanelHostContext value={panelHost}>
      <TraceHost>
        <CanvasHostProvider value={canvasHost}>
          <AnnotationActionsProvider {...annotationActions}>
            <DashboardFrame
              title={spec.title}
              kiosk={kiosk}
              stacked={
                (cardVisible && cardStacked) ||
                (inspecting && inspectStacked) ||
                (specShown && inspectStacked)
              }
            >
              <div className="@container/dash flex min-h-0 min-w-0 flex-[1_1_560px] flex-col">
                {kiosk ? null : (
                  <DashboardTopRow
                    title={spec.title}
                    folder={access.folder}
                    madeBy={madeByBreadcrumb(envelope.dashboard.creator)}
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
                        back={backFromSearch(search)}
                      />
                    }
                    presence={<ViewerNames dashboardId={dashboardId} />}
                    tools={tools}
                  />
                )}
                {kiosk || draft === null ? null : (
                  <DraftBar
                    draft={draft}
                    latestVersion={latestVersion}
                    titles={draftTitles}
                    view={draftView}
                    onView={setDraftView}
                  />
                )}
                {kiosk || draftShown ? null : (
                  <>
                    <VariablesBar
                      states={states}
                      unverified={unverified.variables}
                      onSelect={select}
                    />
                    <DashboardLinks
                      links={spec.links}
                      dashboardId={dashboardId}
                      timeOptions={timeOptions}
                      scope={{
                        vars: selections,
                        from: effectiveFrom,
                        to: effectiveTo,
                      }}
                    />
                  </>
                )}
                {range.tooLong && !kiosk ? (
                  <p
                    role="alert"
                    className="pr-2.5 pb-2.5 pl-4 text-13 text-destructive"
                  >
                    The time range is longer than {maxRangeDays} days, so panels
                    cannot load. Choose a shorter range.
                  </p>
                ) : null}
                <LayoutAnnouncer />
                <main
                  ref={gridBox}
                  data-export-pane=""
                  className={cn(
                    "min-h-0 flex-1 overflow-auto pt-1 pr-2.5 pb-2.5 pl-4",
                    toolsShown &&
                      !kiosk &&
                      !editingPanel &&
                      "pb-16 narrow:pb-2.5"
                  )}
                >
                  <ActionProvider value={actionContext}>
                    {draftShown ? (
                      <DraftGrid draft={draft} />
                    ) : viewed ? (
                      <ViewedPanel
                        panel={viewed}
                        selections={selections}
                        renderPanel={renderPanel}
                        onBack={closeView}
                      />
                    ) : isBlankDashboard(spec) ? (
                      <NoPanels
                        mayEdit={permissions.edit}
                        onAddPanel={addPanel}
                        blockedBy={detailsBlockedBy}
                      />
                    ) : (
                      <DashboardGrid
                        dashboardId={dashboardId}
                        spec={spec}
                        selections={selections}
                        values={values}
                        editable={pressArranges && layout !== undefined}
                        layout={layout}
                        onLayoutChange={layout ? setLayout : undefined}
                        selectedId={selectedId}
                        newPanelIds={editing ? undefined : freshPanels}
                        renderPanel={renderPanel}
                      />
                    )}
                  </ActionProvider>
                </main>
                {kiosk || editingPanel ? null : (
                  <CanvasTools permissions={permissions} idle={!editing} />
                )}
              </div>
              {mountedCard !== null ? (
                <ActivityCard
                  view={mountedCard}
                  hidden={cardView === null}
                  dashboardId={dashboardId}
                  apiId={envelope.dashboard.id}
                  spec={savedSpec}
                  version={version}
                  latestVersion={latestVersion}
                  pinned={pinned}
                  canEdit={mayOpenEditor}
                  folder={access.folder}
                  canManage={permissions.manage}
                  madeBy={madeByBreadcrumb(envelope.dashboard.creator)}
                  back={backFromSearch(search)}
                  timeRange={range.chosen}
                  selections={ready ? selections : null}
                  composerRef={composerRef}
                  guardRef={editGuard}
                  onSelectPanel={flashPanel}
                  onClose={closeCard}
                />
              ) : null}
              {inspecting && inspectPanel !== undefined ? (
                <PublishedInspectPane
                  store={inspectTargets}
                  panelId={inspectPanel.id}
                  title={panelTitle(inspectPanel)}
                  tab={search.inspectTab ?? "data"}
                  variables={variables}
                  zone={displayZone(inspectPanel.timezone, viewZone)}
                  onClose={closeInspect}
                  wide={inspectWide}
                />
              ) : null}
              <div ref={setPanelHost} data-panel-host="" className="contents">
                {kiosk ? null : <InboxPanel />}
              </div>
              {specOpen ? (
                <SpecJsonPane
                  dashboardId={dashboardId}
                  spec={envelopeSpec}
                  version={envelopeVersion}
                  hidden={!specShown}
                  opener={findMoreMenuButton}
                  onClose={closeSpec}
                />
              ) : null}
              {kiosk ? <ShortcutsHost /> : null}
              <UnsavedBar dashboardId={dashboardId} />
              {dialogs}
            </DashboardFrame>
          </AnnotationActionsProvider>
        </CanvasHostProvider>
      </TraceHost>
    </PanelHostContext>
  )
}
