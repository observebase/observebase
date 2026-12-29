import type { ReactNode } from "react"

import { InboxPanel } from "@/inbox/inbox-panel"
import { displayZone } from "@/lib/time"
import { ShortcutsHost } from "@/shortcuts/shortcuts-dialog"
import { panelTitle } from "@/spec"

import { findMoreMenuButton } from "./edit/layout-store"
import { PublishedInspectPane } from "./published-inspect-pane"
import type { DashboardSearch } from "./search"
import { SpecJsonPane } from "./spec-json/spec-json-pane"
import type { usePanelInputs } from "./use-panel-inputs"
import type { ShownSpec } from "./use-shown-spec"
import type { ViewMode } from "./use-view-mode"

type Props = {
  dashboardId: string
  search: DashboardSearch
  shown: ShownSpec
  inputs: ReturnType<typeof usePanelInputs>
  mode: ViewMode
  card: ReactNode
  hostRef: (element: HTMLDivElement | null) => void
}

export function DashboardPanes({
  dashboardId,
  search,
  shown: { latest },
  inputs: { variables, range },
  mode: { kiosk, dock, inspected },
  card,
  hostRef,
}: Props) {
  return (
    <>
      {card}
      {dock.inspecting && inspected.panel !== undefined ? (
        <PublishedInspectPane
          store={inspected.targets}
          panelId={inspected.panel.id}
          title={panelTitle(inspected.panel)}
          tab={search.inspectTab ?? "data"}
          variables={variables}
          zone={displayZone(inspected.panel.timezone, range.viewZone)}
          onClose={inspected.close}
          wide={inspected.wide}
        />
      ) : null}
      <div ref={hostRef} data-panel-host="" className="contents">
        {kiosk ? null : <InboxPanel />}
      </div>
      {dock.specOpen ? (
        <SpecJsonPane
          dashboardId={dashboardId}
          spec={latest.spec}
          version={latest.version}
          hidden={!dock.specShown}
          opener={findMoreMenuButton}
          onClose={dock.closeSpec}
        />
      ) : null}
      {kiosk ? <ShortcutsHost /> : null}
    </>
  )
}
