import { useQuery } from "@tanstack/react-query"
import { useEffect, useRef, useState } from "react"

import { useNow } from "@/components/relative-time"
import { StatusIcon } from "@/components/status-label"
import { Skeleton } from "@/components/ui/skeleton"
import {
  asDashboardSpec,
  dashboardVersionQuery,
  type DashboardEnvelope,
} from "@/dashboards/queries"
import { panelDatasourceUids } from "@/dashboards/panel-datasources"
import { lowerFirst } from "@/lib/text"
import { formatShortRelative } from "@/lib/time"
import { joinNames } from "@/observebase/conversation"
import {
  allPanels,
  datasourceVariableDefaults,
  isRowPanel,
  panelTitle,
  type Panel,
} from "@/spec"

import { Button } from "@/components/ui/button"
import { maxPromptLength } from "@/prompts/rules"

import { useSendExample } from "./open-sent"
import { OpenDashboardLink } from "./turn-failure"

function plannedPanels(summary: string | undefined): number | null {
  const match = /(\d+) of (\d+) panels/.exec(summary ?? "")
  return match === null ? null : Number(match[2])
}

function missingPanelsPrompt(prompt: string): string {
  const lead =
    "Add the panels that are still missing from this dashboard. The request was: "
  return (
    lead +
    Array.from(prompt)
      .slice(0, maxPromptLength - lead.length)
      .join("")
  )
}

function MissingPanels({
  dashboardId,
  prompt,
}: {
  dashboardId: string
  prompt: string
}) {
  const { send, pending } = useSendExample()
  return (
    <Button
      variant="outline"
      size="sm"
      className="text-foreground"
      disabled={pending}
      onClick={() => void send(missingPanelsPrompt(prompt), dashboardId)}
    >
      Add the missing panels
    </Button>
  )
}

export const thumbnailColumns = 4
const nearViewportMargin = "600px"

const sparklineColors = [
  "stroke-series-1",
  "stroke-series-1",
  "stroke-series-2",
  "stroke-series-3",
]

function sparkline(seed: number, dips: boolean): string {
  return Array.from({ length: 21 }, (_, i) => {
    const wave = Math.sin(i * 0.8 + seed) * 4
    const dip = dips && i > 13 && i < 17 ? -8 : 0
    return `${i * 5},${Math.round(14 + wave + dip)}`
  }).join(" ")
}

export function thumbnailSpan(panel: Panel): number {
  return Math.min(
    thumbnailColumns,
    Math.max(1, Math.round(panel.gridPos.w / 6))
  )
}

function thumbnails(panels: Panel[]): Panel[] {
  const ordered = [...panels].sort((a, b) =>
    a.gridPos.y === b.gridPos.y
      ? a.gridPos.x - b.gridPos.x
      : a.gridPos.y - b.gridPos.y
  )
  const shown: Panel[] = []
  let used = 0
  for (const panel of ordered) {
    used += thumbnailSpan(panel)
    if (used > thumbnailColumns) break
    shown.push(panel)
  }
  return shown
}

export function Thumbnail({ panel, index }: { panel: Panel; index: number }) {
  return (
    <div
      style={{ gridColumn: `span ${thumbnailSpan(panel)}` }}
      className="flex h-[52px] min-w-0 flex-col justify-between rounded-[5px] border p-1.5"
    >
      <span className="truncate text-xs text-muted-foreground">
        {panelTitle(panel)}
      </span>
      <svg
        viewBox="0 0 100 24"
        preserveAspectRatio="none"
        className="h-[22px] w-full"
      >
        <polyline
          points={sparkline(index + 1, index % 2 === 1)}
          fill="none"
          strokeWidth={1.5}
          vectorEffect="non-scaling-stroke"
          className={sparklineColors[index % sparklineColors.length]}
        />
      </svg>
    </div>
  )
}

type Props = {
  partial?: { prompt: string } | undefined
  addMissing: boolean
  dashboardId: string
  version: number
  finishedAt: string | null
  eager: boolean
}

type BodyProps = {
  partial?: { prompt: string } | undefined
  addMissing: boolean
  data: DashboardEnvelope | undefined
  dashboardId: string
  version: number
  finishedAt: string | null
}

function CardBody({
  data,
  dashboardId,
  version,
  finishedAt,
  partial,
  addMissing,
}: BodyProps) {
  const now = useNow()
  const spec = data === undefined ? null : asDashboardSpec(data.version.spec)
  const panels =
    spec === null
      ? []
      : allPanels(spec)
          .map((entry) => entry.panel)
          .filter((panel) => !isRowPanel(panel))
  const defaults = datasourceVariableDefaults(spec?.variables ?? [])
  const uids = [
    ...new Set(panels.flatMap((panel) => panelDatasourceUids(panel, defaults))),
  ]
  const count = panels.length
  const planned =
    partial === undefined ? null : plannedPanels(data?.version.summary)
  const built = planned === null ? String(count) : `${count} of ${planned}`
  const hint =
    spec === null
      ? "Saved"
      : `${built} ${count === 1 && planned === null ? "panel" : "panels"}${
          uids.length > 0 ? ` from ${joinNames(uids)}` : ""
        }${partial === undefined ? "" : ", saved before the run finished"}`
  const shown = thumbnails(panels)

  return (
    <div className="flex flex-col overflow-hidden rounded-card border bg-background">
      {shown.length > 0 ? (
        <div
          aria-hidden="true"
          className="grid grid-cols-4 gap-1.5 border-b p-2.5"
        >
          {shown.map((panel, index) => (
            <Thumbnail key={panel.id} panel={panel} index={index} />
          ))}
        </div>
      ) : null}
      <div className="flex flex-wrap items-center justify-between gap-2.5 px-3.5 py-3">
        <div className="flex min-w-0 flex-col gap-0.5">
          <span className="font-semibold wrap-anywhere">
            {spec?.title ?? "Dashboard"}
          </span>
          <span className="text-xs wrap-anywhere text-muted-foreground">
            {hint}
          </span>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          {partial === undefined || !addMissing ? null : (
            <MissingPanels dashboardId={dashboardId} prompt={partial.prompt} />
          )}
          <OpenDashboardLink
            dashboardId={dashboardId}
            title={spec?.title}
            variant="primary"
          />
        </div>
      </div>
      <div className="flex items-center gap-1.5 border-t px-3.5 py-[9px] text-xs text-muted-foreground">
        <StatusIcon tone="ok" />
        <span>
          Saved as version {version}
          {finishedAt === null ? null : (
            <>
              {", "}
              <time dateTime={finishedAt}>
                {lowerFirst(formatShortRelative(finishedAt, now))}
              </time>
            </>
          )}
        </span>
      </div>
    </div>
  )
}

export function ResultCard({
  dashboardId,
  version,
  finishedAt,
  eager,
  partial,
  addMissing,
}: Props) {
  const card = useRef<HTMLDivElement>(null)
  const [nearViewport, setNearViewport] = useState(false)
  const fetchVersion = eager || nearViewport
  const query = useQuery({
    ...dashboardVersionQuery(dashboardId, version),
    enabled: fetchVersion,
  })

  useEffect(() => {
    const element = card.current
    if (
      fetchVersion ||
      element === null ||
      typeof IntersectionObserver === "undefined"
    ) {
      return
    }
    const observer = new IntersectionObserver(
      (entries) => {
        if (entries.some((entry) => entry.isIntersecting)) {
          setNearViewport(true)
        }
      },
      { rootMargin: nearViewportMargin }
    )
    observer.observe(element)
    return () => observer.disconnect()
  }, [fetchVersion])

  return (
    <div ref={card}>
      {query.data === undefined && !query.isError ? (
        <Skeleton className="h-[172px] rounded-card" />
      ) : (
        <CardBody
          data={query.data}
          dashboardId={dashboardId}
          version={version}
          finishedAt={finishedAt}
          partial={partial}
          addMissing={addMissing}
        />
      )}
    </div>
  )
}
