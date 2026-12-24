import { useRef, useState } from "react"
import { Link } from "@tanstack/react-router"
import { CompassIcon, CopyIcon, PinIcon } from "lucide-react"

import type { components } from "@/api/schema.gen"
import { Button, buttonVariants } from "@/components/ui/button"
import { panelBodySize } from "@/dashboards/panel-chrome"
import { EvidencePanel } from "@/answers/evidence-panel"
import { useAnswerPanelData, type Answer } from "@/answers/queries"
import { cn } from "@/lib/utils"
import { Sparkline } from "@/panels/stat/sparkline"
import { sparklinePoints } from "@/panels/stat/sparkline-points"
import { headerPx, rowHeightOf, rowHeightPx } from "@/panels/table/table-layout"
import { displayWithDefaults, type DataPanel, type Panel } from "@/spec"

import { EvidenceFigure } from "./claims"
import type { EvidenceItem } from "./claims-model"
import { copyQuery, useExploreTarget } from "./evidence-actions"
import { useChatPins } from "./evidence-context"
import {
  evidenceDataPanel,
  firstQueryText,
  railTableHeight,
  readMeta,
  sparklineSeries,
} from "./evidence-rail-model"
import { PinPanel } from "./pin-panels"

type AgentStep = components["schemas"]["AgentStep"]

export type RailLayout = "panel" | "sheet"

const railChartHeight = 200
const sparklineColumns = 48

function tableSizes(panel: DataPanel) {
  const display = displayWithDefaults(
    "table",
    "display" in panel ? panel.display : undefined
  )
  return {
    chrome: 100 - panelBodySize(0, 100, false, false).height,
    header: headerPx,
    row: rowHeightPx(rowHeightOf(display)),
  }
}

function EvidenceSparkline({
  answerId,
  panel,
  item,
  layout,
}: {
  answerId: string
  panel: Panel
  item: EvidenceItem
  layout: RailLayout
}) {
  const query = useAnswerPanelData({
    answerId,
    panel,
    from: item.from,
    to: item.to,
    maxDataPoints: sparklineColumns,
    enabled: true,
  })
  const points = sparklineSeries(query.data?.frames ?? [])
  if (points.length === 0) return null
  return (
    <span
      className={cn(
        "block w-full",
        layout === "sheet"
          ? "h-24 py-1 text-series-1"
          : "h-6 text-muted-foreground"
      )}
    >
      <Sparkline
        line={sparklinePoints(points, sparklineColumns)}
        stroke="currentColor"
        area={false}
      />
    </span>
  )
}

function ItemFooter({
  panel,
  item,
  finding,
  requestId,
  query,
  layout,
}: {
  panel: DataPanel
  item: EvidenceItem
  finding: Answer
  requestId: string
  query: string | null
  layout: RailLayout
}) {
  const explore = useExploreTarget(panel, item)
  const chat = useChatPins()
  const trigger = useRef<HTMLButtonElement>(null)
  const [pinning, setPinning] = useState(false)
  const canPin = chat?.canPin === true
  const pinPanel = pinning ? (
    <PinPanel
      where="dashboard"
      panel={panel}
      item={item}
      finding={finding}
      requestId={requestId}
      onClose={() => setPinning(false)}
      trigger={trigger}
    />
  ) : null
  if (layout === "sheet") {
    if (explore === null && !canPin) return null
    return (
      <div className="flex gap-2 pt-1">
        {explore === null ? null : (
          <Link
            {...explore}
            className={cn(
              buttonVariants({ variant: "outline" }),
              "h-11 flex-1 bg-background"
            )}
          >
            Open in Explore
          </Link>
        )}
        {canPin ? (
          <Button
            ref={trigger}
            type="button"
            variant="outline"
            className="h-11 flex-1 bg-background"
            aria-label={`Pin ${item.label}: ${item.title}`}
            onClick={() => setPinning(true)}
          >
            <PinIcon aria-hidden="true" />
            Pin
          </Button>
        ) : null}
        {pinPanel}
      </div>
    )
  }
  if (explore === null && query === null && !canPin) return null
  return (
    <div className="flex flex-wrap items-center gap-1">
      {explore === null ? null : (
        <Link
          {...explore}
          className={cn(
            buttonVariants({ variant: "ghost", size: "xs" }),
            "text-muted-foreground"
          )}
        >
          <CompassIcon aria-hidden="true" />
          Open in Explore
        </Link>
      )}
      {query === null ? null : (
        <Button
          type="button"
          variant="ghost"
          size="xs"
          className="text-muted-foreground"
          onClick={() => void copyQuery(query)}
        >
          <CopyIcon aria-hidden="true" />
          Copy query
        </Button>
      )}
      {canPin ? (
        <Button
          ref={trigger}
          type="button"
          variant="ghost"
          size="xs"
          className="text-muted-foreground"
          aria-label={`Pin ${item.label}: ${item.title}`}
          onClick={() => setPinning(true)}
        >
          <PinIcon aria-hidden="true" />
          Pin
        </Button>
      ) : null}
      {pinPanel}
    </div>
  )
}

export function RailEvidenceItem({
  item,
  requestId,
  finding,
  panel,
  step,
  layout,
  expanded,
  onExpand,
}: {
  item: EvidenceItem
  requestId: string
  finding: Answer
  panel: Panel | undefined
  step: AgentStep | null
  layout: RailLayout
  expanded: boolean
  onExpand: () => void
}) {
  const [showAll, setShowAll] = useState(false)
  const dataPanel =
    panel === undefined ? null : evidenceDataPanel([panel], item.id)
  const query = dataPanel === null ? null : firstQueryText(dataPanel)
  const table = dataPanel?.type === "table"
  const meta = step === null ? null : readMeta(step, table, showAll)
  const rows = step?.query?.rows ?? 0
  const height =
    table && rows > 0
      ? railTableHeight(rows, showAll, tableSizes(dataPanel))
      : railChartHeight

  if (!expanded) {
    return (
      <EvidenceFigure
        item={item}
        requestId={requestId}
        selected={false}
        placement="rail"
        panel={panel}
      >
        <button
          type="button"
          aria-label={`Show ${item.label}: ${item.title}`}
          onClick={onExpand}
          className="flex min-h-6 w-full items-center rounded-control text-left text-xs text-muted-foreground outline-none hover:bg-muted focus-visible:ring-2 focus-visible:ring-ring"
        >
          {panel?.type === "timeseries" ? (
            <EvidenceSparkline
              answerId={finding.id}
              panel={panel}
              item={item}
              layout={layout}
            />
          ) : (
            <span className="px-1">Show the chart</span>
          )}
        </button>
      </EvidenceFigure>
    )
  }

  return (
    <EvidenceFigure
      item={item}
      requestId={requestId}
      selected={false}
      placement="rail"
      panel={panel}
    >
      <div className="flex flex-col gap-2">
        {query === null ? null : (
          <code
            className={cn(
              "rounded-control bg-muted font-mono text-xs wrap-anywhere whitespace-pre-wrap",
              layout === "sheet"
                ? "block px-3 py-2.5 leading-relaxed"
                : "line-clamp-4 px-2 py-1"
            )}
          >
            {query}
          </code>
        )}
        {meta === null ? null : (
          <p className="flex flex-wrap items-baseline gap-x-2 text-xs text-muted-foreground">
            <span>{meta.text}</span>
            {meta.hiddenRows === null ? null : (
              <button
                type="button"
                onClick={() => setShowAll(true)}
                className="rounded-sm text-foreground underline outline-none focus-visible:ring-2 focus-visible:ring-ring"
              >
                Show all {meta.hiddenRows}
              </button>
            )}
          </p>
        )}
        {panel === undefined ? null : (
          <EvidencePanel
            answerId={finding.id}
            panel={panel}
            from={item.from}
            to={item.to}
            height={height}
            header={false}
          />
        )}
        {dataPanel === null ? null : (
          <ItemFooter
            panel={dataPanel}
            item={item}
            finding={finding}
            requestId={requestId}
            query={query}
            layout={layout}
          />
        )}
      </div>
    </EvidenceFigure>
  )
}
