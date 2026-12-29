import { memo, useEffect, useRef } from "react"

import type { Selections } from "@/api/keys"
import {
  panelBodySize,
  PanelChrome,
  showsNoticeRow,
} from "@/dashboards/panel-chrome"
import { panelNotice } from "@/dashboards/panel-notice"
import { stateScope, type PanelSource } from "@/dashboards/panel-source"
import { PreparedPanelBody } from "@/dashboards/prepared-panel-body"
import { useInView } from "@/dashboards/use-in-view"
import { maxDataPointsFor, usePanelData } from "@/dashboards/use-panel-data"
import {
  panelErrorOf,
  useBlockedError,
  usePanelState,
  usePreparedPanel,
} from "@/dashboards/use-prepared-panel"
import { isRenderable, preloadRenderer } from "@/panels"
import type { SharedCursor } from "@/panels/shared-cursor"
import type { DataPanel, LayoutPanel, Variable } from "@/spec"

import { availableOnPublicLink } from "./supported"

type Props = {
  source: PanelSource
  cursor: SharedCursor
  panel: LayoutPanel
  reused: DataPanel | undefined
  variables: readonly Variable[]
  title: string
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
  onTimeRangeSelect: (fromMs: number, toMs: number) => void
}

function UnavailablePanel() {
  return (
    <div className="flex size-full items-center justify-center p-3 text-center text-sm text-muted-foreground">
      Not available on a public link
    </div>
  )
}

export const PublicPanel = memo(function PublicPanel({
  source,
  cursor,
  panel: sourcePanel,
  reused,
  variables,
  title,
  width,
  height,
  from,
  to,
  timezone,
  rangeFrom,
  rangeTo,
  selections,
  selectionsReady,
  blockedBy,
  onRetryBlocked,
  refreshMs,
  onTimeRangeSelect,
}: Props) {
  const ref = useRef<HTMLDivElement>(null)
  const { seen, inView } = useInView(ref)
  const prepared = usePreparedPanel({
    panel: sourcePanel,
    title,
    reused,
    variables,
    selections,
  })
  const { panel, dataPanel } = prepared
  const wholeBody = panelBodySize(Math.floor(width), Math.floor(height))
  const available = availableOnPublicLink(panel.type)
  const supported = available && isRenderable(panel.type)

  useEffect(() => {
    if (seen && supported) preloadRenderer(panel.type)
  }, [seen, supported, panel.type])

  const requested = dataPanel ?? panel
  const query = usePanelData({
    source,
    panel: requested,
    from,
    to,
    timezone,
    vars: selections,
    maxDataPoints: maxDataPointsFor(requested, wholeBody.width),
    refreshMs,
    enabled: dataPanel !== undefined && supported && seen && selectionsReady,
    inView,
  })
  const blockedError = useBlockedError(blockedBy)
  const drawnState = usePanelState(prepared, query, {
    supported,
    blockedBy,
    selections,
  })
  const state = available ? drawnState : "ready"

  const notice = panelNotice(
    query,
    query.data?.meta.unapplied_filters,
    dataPanel?.timezone,
    timezone
  )
  const body = panelBodySize(
    Math.floor(width),
    Math.floor(height),
    showsNoticeRow(state, notice)
  )

  return (
    <div ref={ref} className="size-full">
      <PanelChrome
        panel={panel}
        state={state}
        error={panelErrorOf(query, blockedError)}
        refreshing={query.isFetching && query.data !== undefined}
        notice={notice}
        onRetry={() => (blockedError ? onRetryBlocked() : void query.refetch())}
      >
        {available ? null : <UnavailablePanel />}
        {supported ? (
          <PreparedPanelBody
            prepared={prepared}
            data={query.data}
            width={body.width}
            height={body.height}
            stateScope={stateScope(source)}
            cursor={cursor}
            onTimeRangeSelect={onTimeRangeSelect}
            vars={selections}
            timezone={timezone}
            from={rangeFrom}
            to={rangeTo}
          />
        ) : null}
      </PanelChrome>
    </div>
  )
})
