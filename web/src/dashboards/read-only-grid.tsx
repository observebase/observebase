import { useMemo, useRef, useState } from "react"

import { createSharedCursor } from "@/panels/shared-cursor"
import { isDataPanel, sourcePanelOf, type Dashboard } from "@/spec"
import type { TextField } from "@/message-field/text-field"

import { DashboardGrid } from "./dashboard-grid"
import { PanelContainer } from "./panel-container"
import { mixesDatasources } from "./panel-datasources"
import type { VariableSource } from "./panel-source"
import { useBlockedPanels } from "./use-blocked-panels"
import { useVariables } from "./use-variables"

const noPanels: ReadonlySet<string> = new Set()
const noUrlVars: Record<string, string[]> = {}

function ignoreFocus() {}

export function ReadOnlyGrid({
  gridId,
  source,
  spec,
  fresh = noPanels,
  highlighted = noPanels,
}: {
  gridId: string
  source: VariableSource
  spec: Dashboard
  fresh?: ReadonlySet<string>
  highlighted?: ReadonlySet<string>
}) {
  const variables = useMemo(() => spec.variables ?? [], [spec])
  const { selections, values, ready, blocking } = useVariables({
    source,
    variables,
    from: spec.time.from,
    to: spec.time.to,
    ...(spec.timezone === undefined ? {} : { timezone: spec.timezone }),
    urlVars: noUrlVars,
  })
  const mixedDatasources = useMemo(
    () => mixesDatasources(spec, selections),
    [spec, selections]
  )
  const [cursor] = useState(createSharedCursor)
  const composerRef = useRef<TextField>(null)
  const { blockedBy, onRetryBlocked } = useBlockedPanels(blocking)

  return (
    <DashboardGrid
      dashboardId={gridId}
      spec={spec}
      selections={selections}
      values={values}
      newPanelIds={fresh}
      renderPanel={(item, size) => (
        <PanelContainer
          source={source}
          cursor={cursor}
          panel={item.panel}
          reused={
            isDataPanel(item.panel)
              ? sourcePanelOf(spec, item.panel)
              : undefined
          }
          variables={variables}
          title={item.title}
          repeatOf={item.key === item.panel.id ? undefined : item.panel.id}
          width={size.width}
          height={size.height}
          from={spec.time.from}
          to={spec.time.to}
          timezone={spec.timezone}
          rangeFrom={spec.time.from}
          rangeTo={spec.time.to}
          selections={item.selections}
          selectionsReady={ready}
          blockedBy={blockedBy}
          onRetryBlocked={onRetryBlocked}
          refreshMs={null}
          mixedDatasources={mixedDatasources}
          editable={false}
          layoutSession={false}
          openComments={0}
          unverifiedReason={undefined}
          highlighted={highlighted.has(item.panel.id)}
          editingPanel={false}
          canComment={false}
          canEdit={false}
          canPropose={false}
          focusOnRender={false}
          onFocused={ignoreFocus}
          composerRef={composerRef}
        />
      )}
    />
  )
}
