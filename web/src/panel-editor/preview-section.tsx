import { useQuery } from "@tanstack/react-query"
import { CheckIcon, CircleAlertIcon, LoaderCircleIcon } from "lucide-react"
import { useEffect, useMemo, useRef, useState } from "react"

import type { Selections } from "@/api/keys"
import { useNow } from "@/components/relative-time"
import { Skeleton } from "@/components/ui/skeleton"
import type { PanelSource } from "@/dashboards/panel-source"
import { maxDataPointsFor, usePanelData } from "@/dashboards/use-panel-data"
import { sameJson, stableJson } from "@/lib/json"
import { describeRange, displayZone } from "@/lib/time"
import { useSpecValidator } from "@/lib/use-spec-validator"
import { PanelBody, StaticPanelBody } from "@/panels/panel-body"
import { noSharedCursor } from "@/panels/shared-cursor"
import { prepareFrames } from "@/panels/transforms"
import {
  isDataPanel,
  isPanelQuery,
  queryRef,
  reusesPanel,
  type DataPanel,
  type Dashboard,
  type SpecValidator,
} from "@/spec"

import type { EditablePanel } from "./draft"
import { withPanel } from "./panel-json"
import {
  previewBlocksSave,
  inlineErrorRef,
  previewErrorText,
  previewStatusText,
  seriesCount,
  type PreviewStatus,
} from "./preview-status"
import { blockPreviewQuery, previewQuery } from "./queries"
import { useDebouncedValue } from "@/lib/use-debounced-value"

export type PreviewTarget =
  | { kind: "dashboard"; dashboardId: string; version: number }
  | { kind: "block"; observationId: string; blockId: string | null }

export type PreviewSectionProps = {
  target: PreviewTarget
  spec: Dashboard
  baseVersion: number
  base: EditablePanel
  draft: EditablePanel
  timeRange: { from?: string; to?: string }
  selections: Selections | null
  onSaveBlockedChange: (blocked: boolean) => void
  inlineErrorRefs: ReadonlySet<string>
}

const debounceMs = 600
function chartHeightFor(width: number) {
  return width < 480 ? 140 : 200
}
const noSelections: Selections = {}
const noSource: PanelSource = { kind: "version", dashboardId: "", version: 0 }

function ignoreSelection() {}

function useContentWidth() {
  const ref = useRef<HTMLElement>(null)
  const [width, setWidth] = useState(0)
  useEffect(() => {
    const element = ref.current
    if (!element) return
    const observer = new ResizeObserver(([entry]) => {
      if (entry === undefined) return
      setWidth(Math.floor(entry.contentRect.width))
    })
    observer.observe(element)
    return () => observer.disconnect()
  }, [])
  return { ref, width }
}

function previewScope(target: PreviewTarget): string {
  return target.kind === "dashboard"
    ? target.dashboardId
    : `${target.observationId}:${target.blockId ?? "new"}`
}

function savedSourceOf(
  target: PreviewTarget,
  baseVersion: number
): PanelSource | null {
  if (target.kind === "dashboard") {
    return {
      kind: "version",
      dashboardId: target.dashboardId,
      version: baseVersion,
    }
  }
  if (target.blockId === null) return null
  return {
    kind: "block",
    observationId: target.observationId,
    blockId: target.blockId,
    version: baseVersion,
  }
}

type DraftProblem =
  | { kind: "empty"; ref: string }
  | { kind: "invalid"; reason: string | undefined }

function draftProblem(
  spec: Dashboard,
  draft: DataPanel,
  validate: SpecValidator | undefined
): DraftProblem | null {
  if (validate === undefined) return { kind: "invalid", reason: undefined }
  const emptyAt = draft.queries.findIndex(
    (query) => isPanelQuery(query) && query.query.trim() === ""
  )
  const empty = draft.queries[emptyAt]
  if (empty !== undefined) {
    return { kind: "empty", ref: queryRef(empty, emptyAt) }
  }
  const placed = withPanel(spec, draft.id, draft)
  if (placed === null) return { kind: "invalid", reason: undefined }
  const result = validate(placed)
  return result.valid
    ? null
    : { kind: "invalid", reason: result.issues[0]?.message }
}

function StatusIcon({ kind }: { kind: PreviewStatus["kind"] }) {
  switch (kind) {
    case "ok":
      return <CheckIcon aria-hidden="true" className="size-3 text-status-ok" />
    case "invalid":
    case "error":
      return (
        <CircleAlertIcon
          aria-hidden="true"
          className="size-3 text-status-critical"
        />
      )
    case "empty":
      return null
    case "running":
    case "waiting":
      return (
        <LoaderCircleIcon
          aria-hidden="true"
          className="size-3 motion-safe:animate-spin"
        />
      )
  }
}

function PreviewHeader({
  status,
  range,
}: {
  status: PreviewStatus
  range: string
}) {
  const now = useNow()
  return (
    <div className="flex flex-wrap items-center justify-between gap-x-3 gap-y-1.5 pb-1.5 pl-2 text-xs text-muted-foreground">
      <span
        role="status"
        aria-live="polite"
        className="flex items-center gap-1.5"
      >
        <StatusIcon kind={status.kind} />
        {previewStatusText(status, now)}
      </span>
      <span>{range}</span>
    </div>
  )
}

type DataPreviewProps = Omit<PreviewSectionProps, "draft"> & {
  draft: DataPanel
  width: number
}

type RunInput = Pick<
  PreviewSectionProps,
  "target" | "spec" | "baseVersion" | "timeRange"
> & {
  panel: DataPanel
  vars: Selections
  maxDataPoints: ReturnType<typeof maxDataPointsFor>
  enabled: boolean
}

function useDraftPreview({
  target,
  spec,
  baseVersion,
  panel,
  timeRange,
  vars,
  maxDataPoints,
  enabled,
}: RunInput) {
  const request = {
    panel,
    from: timeRange.from,
    to: timeRange.to,
    timezone: spec.timezone,
    selections: vars,
    maxDataPoints,
  }
  return useQuery({
    ...(target.kind === "dashboard"
      ? previewQuery({
          ...request,
          dashboardId: target.dashboardId,
          version: target.version,
        })
      : blockPreviewQuery({
          ...request,
          observationId: target.observationId,
          blockId: target.blockId,
          version: baseVersion,
        })),
    enabled,
  })
}

function useSavedResults({
  target,
  spec,
  baseVersion,
  base,
  panel,
  timeRange,
  vars,
  maxDataPoints,
  enabled,
}: RunInput & { base: EditablePanel }) {
  const savedSource = useMemo(
    () => savedSourceOf(target, baseVersion),
    [target, baseVersion]
  )
  const changed =
    savedSource !== null &&
    isDataPanel(base) &&
    (!sameJson(base.queries, panel.queries) ||
      base.datasource !== panel.datasource)
  const saved = usePanelData({
    source: savedSource ?? noSource,
    panel: base,
    from: timeRange.from,
    to: timeRange.to,
    timezone: spec.timezone,
    vars,
    maxDataPoints,
    refreshMs: null,
    enabled: changed && enabled,
    inView: true,
  })
  return changed ? saved.data : undefined
}

function PreviewPlaceholder({
  status,
  height,
}: {
  status: PreviewStatus
  height: number
}) {
  switch (status.kind) {
    case "error":
      return status.inlineRef === undefined ? (
        <div
          role="alert"
          className="flex items-center justify-center px-4 text-center text-13 text-status-critical"
          style={{ height }}
        >
          {status.text}
        </div>
      ) : (
        <div style={{ height }} />
      )
    case "invalid":
    case "empty":
      return <div style={{ height }} />
    default:
      return <Skeleton style={{ height }} />
  }
}

function DataPreview({
  target,
  spec,
  baseVersion,
  base,
  draft,
  timeRange,
  selections,
  width,
  onSaveBlockedChange,
  inlineErrorRefs,
}: DataPreviewProps) {
  const draftJson = stableJson(draft)
  const debounced = useDebouncedValue(draft, draftJson, debounceMs)
  const validate = useSpecValidator()
  const problem = useMemo(
    () => draftProblem(spec, debounced, validate),
    [spec, debounced, validate]
  )
  const valid = problem === null
  const vars = selections ?? noSelections
  const maxDataPoints = maxDataPointsFor(debounced, width)
  const chartHeight = chartHeightFor(width)
  const ready = selections !== null && width > 0

  const preview = useDraftPreview({
    target,
    spec,
    baseVersion,
    panel: debounced,
    timeRange,
    vars,
    maxDataPoints,
    enabled: valid && ready,
  })
  const blocksSave =
    preview.isError &&
    previewBlocksSave(preview.error) &&
    draftJson === stableJson(debounced)
  useEffect(() => {
    onSaveBlockedChange(blocksSave)
  }, [blocksSave, onSaveBlockedChange])
  useEffect(() => () => onSaveBlockedChange(false), [onSaveBlockedChange])

  const ghost = useSavedResults({
    target,
    spec,
    baseVersion,
    base,
    panel: debounced,
    timeRange,
    vars,
    maxDataPoints,
    enabled: ready,
  })

  const data = preview.data
  const status = useMemo<PreviewStatus>(() => {
    if (problem !== null) return problem
    if (selections === null) return { kind: "waiting" }
    if (preview.isError) {
      return {
        kind: "error",
        text: previewErrorText(preview.error),
        inlineRef: inlineErrorRef(preview.error, inlineErrorRefs),
      }
    }
    if (data === undefined || preview.isPlaceholderData) {
      return { kind: "running" }
    }
    return {
      kind: "ok",
      executedAt: data.meta.executed_at,
      series: seriesCount(
        prepareFrames(debounced, data.frames, undefined, undefined, vars)
      ),
    }
  }, [
    problem,
    selections,
    preview.isError,
    preview.error,
    inlineErrorRefs,
    preview.isPlaceholderData,
    data,
    debounced,
    vars,
  ])

  return (
    <>
      <PreviewHeader
        status={status}
        range={describeRange(
          timeRange.from ?? spec.time.from,
          timeRange.to ?? spec.time.to,
          undefined,
          displayZone(undefined, spec.timezone)
        )}
      />
      {data ? (
        <PanelBody
          panel={debounced}
          data={data}
          {...(ghost === undefined ? {} : { ghost })}
          width={width}
          height={chartHeight}
          stateScope={`preview:${previewScope(target)}`}
          cursor={noSharedCursor}
          onTimeRangeSelect={ignoreSelection}
          vars={vars}
          timezone={spec.timezone}
          from={timeRange.from}
          to={timeRange.to}
        />
      ) : (
        <PreviewPlaceholder status={status} height={chartHeight} />
      )}
      {data && ghost ? (
        <div className="flex flex-wrap gap-x-4 gap-y-0.5 pt-2 pl-[52px] text-xs">
          <span className="flex items-center gap-1.5 text-muted-foreground">
            <span
              aria-hidden="true"
              className="w-3.5 border-t-2 border-dotted border-ghost"
            />
            {target.kind === "dashboard" ? `Saved in v${baseVersion}` : "Saved"}
          </span>
        </div>
      ) : null}
    </>
  )
}

export function PreviewSection({
  target,
  spec,
  baseVersion,
  base,
  draft,
  timeRange,
  selections,
  onSaveBlockedChange,
  inlineErrorRefs,
}: PreviewSectionProps) {
  const { ref, width } = useContentWidth()
  let content = null
  if (width > 0) {
    content = isDataPanel(draft) ? (
      reusesPanel(draft) ? (
        <p className="px-2 py-6 text-center text-13 text-muted-foreground">
          This panel shows another panel's results, so it has no preview of its
          own.
        </p>
      ) : (
        <DataPreview
          target={target}
          spec={spec}
          baseVersion={baseVersion}
          base={base}
          draft={draft}
          timeRange={timeRange}
          selections={selections}
          width={width}
          onSaveBlockedChange={onSaveBlockedChange}
          inlineErrorRefs={inlineErrorRefs}
        />
      )
    ) : (
      <>
        <div className="pb-1.5 pl-2 text-xs text-muted-foreground">Preview</div>
        <StaticPanelBody
          panel={draft}
          width={width}
          height={chartHeightFor(width)}
          vars={selections ?? noSelections}
          from={timeRange.from ?? spec.time.from}
          to={timeRange.to ?? spec.time.to}
        />
      </>
    )
  }
  return (
    <section
      ref={ref}
      aria-label="Preview"
      className="rounded-card border border-border py-2.5 pr-3 pl-1"
    >
      {content}
    </section>
  )
}
