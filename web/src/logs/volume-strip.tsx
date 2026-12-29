import { useId, useMemo } from "react"
import { useQuery } from "@tanstack/react-query"

import { Button } from "@/components/ui/button"
import { Count } from "@/components/ui/count"
import { Skeleton } from "@/components/ui/skeleton"
import { useCoarsePointer } from "@/lib/coarse-pointer"
import { rangePhrase, zonedDateTime } from "@/lib/time"
import { timeTicks } from "@/lib/time-ticks"
import { useAfterMainQuery } from "@/lib/use-after-main-query"
import { cn } from "@/lib/utils"
import type { LogLevelKind } from "@/panels/logs/logs-model"

import { bucketSpans, type BucketSelection } from "./brush"
import { exploreErrorText, retryHelps, shownError, timedOut } from "./explore"
import {
  bucketTotal,
  logVolumeQuery,
  partialVolumeText,
  selectionEdges,
  selectionText,
  tickPlacement,
  volumeBucketText,
  volumeCaption,
  volumeFailureText,
  volumeKindNames,
  volumeKinds,
  volumeLabel,
  volumeTotals,
  uncountedBuckets,
  type LogVolume,
} from "./volume"
import { useBrush } from "./use-brush"
import { useLogsWorkspace } from "./workspace"

const kindClasses: Record<LogLevelKind, string> = {
  error: "bg-status-critical",
  warning: "bg-status-warning",
  info: "bg-series-1",
  other: "bg-muted-foreground/40 dark:bg-muted-foreground/60",
}

const chipClasses =
  "gap-1.5 border-transparent bg-transparent text-muted-foreground aria-pressed:bg-muted aria-pressed:text-foreground data-[dimmed]:opacity-50"

const cardClasses = "flex flex-col gap-2 rounded-card border bg-card px-4 py-3"

const tickCount = 6

function KindSquare({ kind }: { kind: LogLevelKind }) {
  return (
    <span
      aria-hidden="true"
      className={cn("size-2 rounded-chip", kindClasses[kind])}
    />
  )
}

export function VolumeStrip({
  uid,
  query,
  from,
  to,
}: {
  uid: string
  query: string
  from: string
  to: string
}) {
  const { update, results } = useLogsWorkspace()
  const { ready, slow } = useAfterMainQuery(
    results,
    JSON.stringify([uid, query, from, to])
  )
  const linesFailed = shownError(results) !== null && results.data === undefined
  const volume = useQuery({
    ...logVolumeQuery(uid, { query, from, to }),
    enabled: ready && !linesFailed,
  })
  if (slow || linesFailed) return null
  const volumeError = shownError(volume)
  if (volumeError !== null) {
    return (
      <div className={cardClasses}>
        <div className="flex h-7 items-center justify-between gap-3 text-xs leading-4 text-muted-foreground">
          <p>Counts arrive with the volume</p>
          <div
            role="group"
            aria-label="Levels"
            className="flex flex-wrap items-center gap-1"
          >
            <Button
              type="button"
              variant="outline"
              size="xs"
              disabled
              className={chipClasses}
            >
              All
            </Button>
            {volumeKinds.map((kind) => (
              <Button
                key={kind}
                type="button"
                variant="outline"
                size="xs"
                disabled
                className={chipClasses}
              >
                <KindSquare kind={kind} />
                {volumeKindNames[kind]}
              </Button>
            ))}
          </div>
        </div>
        <div
          aria-busy={volume.isFetching}
          className="flex h-12 items-center gap-2 text-13"
        >
          <p className="min-w-0 truncate">
            {volumeFailureText(exploreErrorText(volumeError))}
          </p>
          {retryHelps(volumeError) ? (
            <Button
              type="button"
              variant="outline"
              size="xs"
              disabled={volume.isFetching}
              onClick={() => void volume.refetch()}
            >
              Retry volume
            </Button>
          ) : null}
          {timedOut(volumeError) ? (
            <Button
              type="button"
              variant="ghost"
              size="xs"
              onClick={() => update({ from: "now-15m", to: "now" })}
            >
              Try the last 15 minutes
            </Button>
          ) : null}
        </div>
      </div>
    )
  }
  if (volume.data === undefined) {
    return (
      <Skeleton
        aria-hidden="true"
        className="h-[134px] shrink-0 rounded-card"
      />
    )
  }
  return (
    <VolumeBars
      key={volume.dataUpdatedAt}
      volume={volume.data}
      from={from}
      to={to}
      onZoom={(range) => update(range)}
    />
  )
}

type Buckets = LogVolume["buckets"]

function countedText(
  index: number | null,
  bucket: Buckets[number] | undefined,
  uncounted: number
): string {
  if (index !== null && index < uncounted) return "Not counted"
  return bucket === undefined ? "" : volumeBucketText(bucket)
}

function LevelChips({
  total,
  totals,
  from,
  to,
}: {
  total: number
  totals: ReturnType<typeof volumeTotals>
  from: string
  to: string
}) {
  const {
    levels: { shown, pick, clear },
  } = useLogsWorkspace()
  const picks = useMemo(
    () => (shown === undefined ? null : new Set(shown)),
    [shown]
  )
  const picked = (kind: (typeof volumeKinds)[number]) =>
    picks?.has(kind) ?? false
  return (
    <div
      role="group"
      aria-label="Levels"
      className="flex flex-wrap items-center gap-1"
    >
      <Button
        type="button"
        variant="outline"
        size="xs"
        aria-pressed={picks === null}
        className={chipClasses}
        onClick={clear}
      >
        All
        <Count value={total} selected={picks === null} className="ml-0" />
      </Button>
      {volumeKinds.map((kind) => (
        <Button
          key={kind}
          type="button"
          variant="outline"
          size="xs"
          disabled={totals[kind] === 0 && !picked(kind)}
          title={
            totals[kind] === 0
              ? `No ${volumeKindNames[kind].toLowerCase()} lines ${rangePhrase(from, to)}`
              : undefined
          }
          aria-pressed={picked(kind)}
          data-dimmed={picks !== null && !picks.has(kind) ? "" : undefined}
          className={chipClasses}
          onClick={(event) =>
            pick(kind, event.shiftKey || event.metaKey || event.ctrlKey)
          }
        >
          <KindSquare kind={kind} />
          {volumeKindNames[kind]}
          <Count
            value={totals[kind]}
            selected={picked(kind)}
            className="ml-0"
          />
        </Button>
      ))}
    </div>
  )
}

function Bars({
  buckets,
  shown,
}: {
  buckets: Buckets
  shown: (typeof volumeKinds)[number][]
}) {
  const highest = Math.max(1, ...buckets.map((b) => bucketTotal(b, shown)))
  return buckets.map((bucket) => {
    const lines = bucketTotal(bucket, shown)
    return (
      <div
        key={bucket.start}
        className="flex min-w-0 flex-1 flex-col-reverse"
        style={{ height: `${(lines / highest) * 100}%` }}
      >
        {shown.map((kind) =>
          bucket[kind] > 0 ? (
            <div
              key={kind}
              className={cn("min-h-px basis-0", kindClasses[kind])}
              style={{ flexGrow: bucket[kind] }}
            />
          ) : null
        )}
      </div>
    )
  })
}

function SelectionHandles({
  volume,
  selection,
  onKeyDown,
}: {
  volume: LogVolume
  selection: BucketSelection
  onKeyDown: ReturnType<typeof useBrush>["onHandleKeyDown"]
}) {
  const bucketCount = volume.buckets.length
  const edges = selectionEdges(volume, selection.from, selection.to, undefined)
  return (
    <div role="group" aria-label="Selection handles">
      <button
        type="button"
        aria-label={`Selection start, ${edges.start}. Use arrow keys to move`}
        className="absolute inset-y-0 w-1 -translate-x-1/2 cursor-col-resize rounded-chip bg-ring focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-1 focus-visible:outline-none"
        style={{ left: `${(selection.from / bucketCount) * 100}%` }}
        onKeyDown={(event) => onKeyDown(event, "from")}
      />
      <button
        type="button"
        aria-label={`Selection end, ${edges.end}. Use arrow keys to move`}
        className="absolute inset-y-0 w-1 -translate-x-1/2 cursor-col-resize rounded-chip bg-ring focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-1 focus-visible:outline-none"
        style={{ left: `${((selection.to + 1) / bucketCount) * 100}%` }}
        onKeyDown={(event) => onKeyDown(event, "to")}
      />
    </div>
  )
}

function hoverShift(ratio: number): string {
  if (ratio < 0.15) return "translate-x-0"
  return ratio > 0.85 ? "-translate-x-full" : "-translate-x-1/2"
}

function HoverCard({
  ratio,
  time,
  text,
}: {
  ratio: number
  time: string
  text: string
}) {
  return (
    <div
      aria-hidden="true"
      className={cn(
        "pointer-events-none absolute bottom-full z-10 mb-1 w-max max-w-72 rounded-card border border-border bg-popover p-2 text-xs text-popover-foreground",
        hoverShift(ratio)
      )}
      style={{ left: `${ratio * 100}%` }}
    >
      <p className="text-muted-foreground tabular-nums">{time}</p>
      <p className="tabular-nums">{text}</p>
    </div>
  )
}

function TimeAxis({ buckets }: { buckets: Buckets }) {
  const ticks = timeTicks(
    buckets.map((bucket) => Date.parse(bucket.start)),
    tickCount,
    undefined
  )

  return (
    <div
      aria-hidden="true"
      className="relative h-4 text-11 text-muted-foreground tabular-nums"
    >
      {ticks.map((tick) => {
        const { shift, edge } = tickPlacement(tick.index, buckets.length)
        return (
          <span
            key={tick.index}
            className={cn("absolute whitespace-nowrap", shift)}
            style={edge}
          >
            {tick.label}
          </span>
        )
      })}
    </div>
  )
}

function VolumeBars({
  volume,
  from,
  to,
  onZoom,
}: {
  volume: LogVolume
  from: string
  to: string
  onZoom: (range: { from: string; to: string }) => void
}) {
  const { buckets, total } = volume
  const bucketCount = buckets.length
  const describedBy = useId()
  const brushable = !useCoarsePointer()
  const {
    levels: { hidden },
  } = useLogsWorkspace()
  const totals = useMemo(() => volumeTotals(buckets), [buckets])
  const spans = useMemo(
    () =>
      bucketSpans(
        buckets.map((bucket) => Date.parse(bucket.start)),
        volume.step_ms
      ),
    [buckets, volume.step_ms]
  )
  const brush = useBrush({ bucketCount, brushable, spans, onZoom })
  const { hover, dragging, selection, preview } = brush
  const shown = volumeKinds.filter((kind) => !hidden.has(kind))
  const hovered = hover === null ? undefined : buckets[hover]
  const uncounted = uncountedBuckets(volume)
  const hoveredText = countedText(hover, hovered, uncounted)
  const ratio = hover === null ? 0 : (hover + 0.5) / bucketCount
  const label = volumeLabel(total, totals)

  return (
    <div className={cardClasses}>
      <div className="flex min-h-7 flex-wrap items-center justify-between gap-x-3 gap-y-1 text-xs leading-4 text-muted-foreground">
        <div className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1">
          <p>{volumeCaption(from, to, volume.counted_from)}</p>
          {selection === null ? null : (
            <>
              <p className="text-13 text-foreground tabular-nums">
                {selectionText(volume, selection.from, selection.to, undefined)}
              </p>
              <Button
                type="button"
                variant="outline"
                size="xs"
                onClick={brush.zoom}
              >
                Zoom to selection
              </Button>
              <Button
                type="button"
                variant="ghost"
                size="xs"
                aria-label="Clear the selection"
                onClick={brush.clear}
              >
                Clear
              </Button>
            </>
          )}
        </div>
        <LevelChips total={total} totals={totals} from={from} to={to} />
      </div>
      <div className="relative h-12">
        <div
          role="img"
          tabIndex={0}
          aria-label={brushable ? `${label}, drag to select a range.` : label}
          aria-describedby={describedBy}
          className={cn(
            "flex h-full items-end gap-px rounded-control select-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none",
            brushable && "cursor-col-resize touch-none"
          )}
          {...brush.handlers}
        >
          <Bars buckets={buckets} shown={shown} />
        </div>
        {uncounted === 0 ? null : (
          <div
            aria-hidden="true"
            className="pointer-events-none absolute inset-y-0 left-0 rounded-control bg-muted"
            style={{ width: `${(uncounted / bucketCount) * 100}%` }}
          />
        )}
        {preview === null ? null : (
          <div
            aria-hidden="true"
            className="pointer-events-none absolute inset-y-0 border-x border-ring bg-selection/40"
            style={{
              left: `${(preview.from / bucketCount) * 100}%`,
              width: `${((preview.to - preview.from + 1) / bucketCount) * 100}%`,
            }}
          />
        )}
        {selection === null || dragging ? null : (
          <SelectionHandles
            volume={volume}
            selection={selection}
            onKeyDown={brush.onHandleKeyDown}
          />
        )}
        {hovered === undefined ? null : (
          <HoverCard
            ratio={ratio}
            time={zonedDateTime(hovered.start, undefined)}
            text={hoveredText}
          />
        )}
        <p id={describedBy} aria-live="polite" className="sr-only">
          {hovered === undefined
            ? ""
            : `${zonedDateTime(hovered.start, undefined)}, ${hoveredText}`}
        </p>
      </div>
      <TimeAxis buckets={buckets} />
      {volume.counted_from === undefined ? null : (
        <p role="status" className="text-xs leading-4 text-muted-foreground">
          {partialVolumeText(volume.counted_from, total === 0)}
        </p>
      )}
    </div>
  )
}
