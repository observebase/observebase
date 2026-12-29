import { useCallback, type ComponentProps } from "react"

import type { PanelHealth } from "@/health/use-dashboard-health"
import { isDataPanel, sourcePanelOf } from "@/spec"

import { takesCanvasComments } from "./comment-key"
import type { PanelItem } from "./dashboard-grid"
import { PanelContainer } from "./panel-container"
import type { DashboardPermissions } from "./permissions"
import type { DashboardSearch } from "./search"
import type { usePanelInputs } from "./use-panel-inputs"
import type { ShownSpec } from "./use-shown-spec"
import type { ViewMode } from "./use-view-mode"
import type { Size } from "./viewed-panel"

type ContainerProps = ComponentProps<typeof PanelContainer>

type PanelFindings = {
  openByPanel: ReadonlyMap<string, number>
  panelHealth: ReadonlyMap<string, PanelHealth>
  unverified: ShownSpec["unverified"]
}

function findingsOf(
  { panel, first }: PanelItem,
  { openByPanel, panelHealth, unverified }: PanelFindings
): Pick<ContainerProps, "openComments" | "unverifiedReason" | "health"> {
  const checked = !unverified.panels.has(panel.id)
  return {
    openComments: first ? (openByPanel.get(panel.id) ?? 0) : 0,
    unverifiedReason: unverified.panels.get(panel.id),
    health: first && checked ? panelHealth.get(panel.id) : undefined,
  }
}

type Args = Pick<
  ContainerProps,
  "cursor" | "onFocused" | "composerRef" | "layoutActions"
> &
  Omit<PanelFindings, "unverified"> & {
    dashboardId: string
    search: DashboardSearch
    shown: ShownSpec
    inputs: ReturnType<typeof usePanelInputs>
    mode: ViewMode
    permissions: DashboardPermissions
    flashed: string | null
    panelToFocus: string | undefined
  }

export function usePanelRenderer({
  dashboardId,
  search,
  shown: { spec, editing, pinned, unverified },
  inputs,
  mode,
  permissions: { comment: canComment, edit: canEdit },
  cursor,
  openByPanel,
  panelHealth,
  flashed,
  panelToFocus,
  onFocused,
  composerRef,
  layoutActions,
}: Args) {
  const { from, to, panel: addressedId } = search
  const {
    range: { from: rangeFrom, to: rangeTo, viewZone, refreshMs },
    source,
    variables,
    ready,
    mixedDatasources,
    blockedBy,
    onRetryBlocked,
  } = inputs
  const { kiosk, content, editingPanel, arranging, selectedId } = mode
  const { layoutEditable } = mode
  const { panel: inspectPanel, publishTarget } = mode.inspected
  const inspectedId = mode.dock.inspecting ? inspectPanel?.id : undefined
  const offeredActions =
    canEdit && !editing && !pinned ? layoutActions : undefined
  return useCallback(
    (item: PanelItem, size: Size, viewing = false) => {
      const { panel, first } = item
      const copy = item.key !== panel.id
      const isFirst = (id: string | null | undefined) =>
        first && panel.id === id
      return (
        <PanelContainer
          dashboardId={dashboardId}
          source={source}
          cursor={cursor}
          panel={panel}
          reused={isDataPanel(panel) ? sourcePanelOf(spec, panel) : undefined}
          variables={variables}
          title={item.title}
          repeatOf={copy ? panel.id : undefined}
          width={size.width}
          height={size.height}
          from={from}
          to={to}
          timezone={viewZone}
          rangeFrom={rangeFrom}
          rangeTo={rangeTo}
          selections={item.selections}
          selectionsReady={ready}
          blockedBy={blockedBy}
          onRetryBlocked={onRetryBlocked}
          refreshMs={refreshMs}
          mixedDatasources={mixedDatasources}
          editable={layoutEditable && isFirst(selectedId)}
          arrangeable={arranging && first}
          layoutSession={editing}
          {...findingsOf(item, { openByPanel, panelHealth, unverified })}
          highlighted={panel.id === addressedId || panel.id === flashed}
          selected={!viewing && isFirst(selectedId)}
          editingPanel={editingPanel && isFirst(addressedId)}
          canComment={canComment}
          canEdit={canEdit}
          onCanvas={takesCanvasComments({
            canComment,
            onTv: kiosk,
            viewing,
            editingPanel: editingPanel && panel.id === addressedId,
            copy,
          })}
          canPropose={content === "propose"}
          onToggleResponsive={offeredActions?.toggleResponsive}
          layoutActions={offeredActions}
          focusOnRender={isFirst(panelToFocus)}
          onFocused={onFocused}
          composerRef={composerRef}
          viewing={viewing}
          inspected={isFirst(inspectedId)}
          onInspectTarget={publishTarget}
        />
      )
    },
    [
      addressedId,
      arranging,
      blockedBy,
      canComment,
      canEdit,
      composerRef,
      content,
      cursor,
      dashboardId,
      editing,
      editingPanel,
      flashed,
      from,
      inspectedId,
      kiosk,
      layoutEditable,
      mixedDatasources,
      offeredActions,
      onFocused,
      onRetryBlocked,
      openByPanel,
      panelHealth,
      panelToFocus,
      publishTarget,
      rangeFrom,
      rangeTo,
      ready,
      refreshMs,
      selectedId,
      source,
      spec,
      to,
      unverified,
      variables,
      viewZone,
    ]
  )
}

export type RenderPanel = ReturnType<typeof usePanelRenderer>
