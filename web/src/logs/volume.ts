import { queryOptions } from "@tanstack/react-query"

import { api } from "@/api/client"
import { isRetryable, unwrap } from "@/api/errors"
import { exploreKeys } from "@/api/keys"
import type { components } from "@/api/schema.gen"
import { panelRequestLimiter } from "@/dashboards/limiter"
import type { LogLevelKind } from "@/panels/logs/logs-model"
import { rangePhrase, zonedDateTime } from "@/lib/time"

export type LogVolume = components["schemas"]["LogVolume"]
export type LogVolumeBucket = components["schemas"]["LogVolumeBucket"]
export type VolumeParams = { query: string; from: string; to: string }
export type VolumeTotals = Record<LogLevelKind, number>

export const volumeKinds: readonly LogLevelKind[] = [
  "error",
  "warning",
  "info",
  "other",
]

export const volumeKindNames: Record<LogLevelKind, string> = {
  error: "Error",
  warning: "Warning",
  info: "Info",
  other: "Other",
}

const volumeBuckets = 60

const kindNouns: Record<LogLevelKind, readonly [string, string]> = {
  error: ["error", "errors"],
  warning: ["warning", "warnings"],
  info: ["info", "info"],
  other: ["other", "other"],
}

function logVolumeRequest(
  uid: string,
  { query, from, to }: VolumeParams,
  signal?: AbortSignal
): Promise<LogVolume> {
  return panelRequestLimiter.run(
    () =>
      api
        .POST("/datasources/{uid}/log-volume", {
          params: { path: { uid } },
          body: { query, from, to, buckets: volumeBuckets },
          ...(signal === undefined ? {} : { signal }),
        })
        .then(unwrap),
    signal
  )
}

export function logVolumeQuery(uid: string, params: VolumeParams) {
  return queryOptions({
    queryKey: exploreKeys.volume(uid, params),
    queryFn: ({ signal }) => logVolumeRequest(uid, params, signal),
    staleTime: 0,
    gcTime: 60_000,
    retry: (count, error) => count < 1 && isRetryable(error),
    refetchOnWindowFocus: false,
  })
}

export function newestBucketWith(
  volume: LogVolume,
  kinds: readonly LogLevelKind[]
): { from: string; to: string } | null {
  const bucket = volume.buckets.findLast((candidate) =>
    kinds.some((kind) => candidate[kind] > 0)
  )
  if (bucket === undefined) return null
  const start = Date.parse(bucket.start)
  if (Number.isNaN(start)) return null
  return {
    from: new Date(start).toISOString(),
    to: new Date(start + volume.step_ms).toISOString(),
  }
}

type Range = { from: string; to: string }

export function newestLevelsMove(
  newest: Range | null,
  range: Range,
  page: { page: number; hasNext: boolean } | null
): Range | { page: number } | null {
  if (newest === null) return null
  if (newest.from !== range.from || newest.to !== range.to) return newest
  return page?.hasNext === true ? { page: page.page + 1 } : null
}

export function volumeTotals(
  buckets: readonly LogVolumeBucket[]
): VolumeTotals {
  const totals: VolumeTotals = { error: 0, warning: 0, info: 0, other: 0 }
  for (const bucket of buckets) {
    for (const kind of volumeKinds) totals[kind] += bucket[kind]
  }
  return totals
}

function count(value: number): string {
  return value.toLocaleString("en")
}

export function bucketTotal(
  bucket: LogVolumeBucket,
  kinds: readonly LogLevelKind[] = volumeKinds
): number {
  return kinds.reduce((sum, kind) => sum + bucket[kind], 0)
}

function lineCount(lines: number): string {
  return `${count(lines)} ${lines === 1 ? "line" : "lines"}`
}

export function volumeBucketText(bucket: LogVolumeBucket): string {
  const parts = volumeKinds
    .filter((kind) => bucket[kind] > 0)
    .map((kind) => {
      const [one, many] = kindNouns[kind]
      return `${count(bucket[kind])} ${bucket[kind] === 1 ? one : many}`
    })
  const lines = lineCount(bucketTotal(bucket))
  return parts.length === 0 ? lines : `${lines}: ${parts.join(", ")}`
}

export function selectionEdges(
  volume: Pick<LogVolume, "buckets" | "step_ms">,
  fromIndex: number,
  toIndex: number,
  zone: string | undefined
): { start: string; end: string } {
  const first = volume.buckets[fromIndex]
  const last = volume.buckets[toIndex]
  if (first === undefined || last === undefined) {
    throw new RangeError(`no volume bucket at ${fromIndex} or ${toIndex}`)
  }
  const startMs = Date.parse(first.start)
  const endMs = Date.parse(last.start) + volume.step_ms
  const start = zonedDateTime(startMs, zone)
  const end = zonedDateTime(endMs, zone)
  const cut = volume.step_ms % 60_000 === 0 ? 16 : 19
  const sameDay = start.slice(0, 10) === end.slice(0, 10)
  return sameDay
    ? { start: start.slice(11, cut), end: end.slice(11, cut) }
    : { start: start.slice(0, cut), end: end.slice(0, cut) }
}

export function selectionText(
  volume: Pick<LogVolume, "buckets" | "step_ms">,
  fromIndex: number,
  toIndex: number,
  zone: string | undefined
): string {
  const { start, end } = selectionEdges(volume, fromIndex, toIndex, zone)
  const lines = bucketTotal({
    start: "",
    ...volumeTotals(volume.buckets.slice(fromIndex, toIndex + 1)),
  })
  return `Selected ${start} to ${end}, ${lineCount(lines)}`
}

export function volumeFailureText(reason: string): string {
  return `The volume query did not finish (${reason.replace(/\.$/, "")}). The lines below are complete.`
}

export function volumeLabel(total: number, totals: VolumeTotals): string {
  const lines = lineCount(total)
  const parts = volumeKinds
    .filter((kind) => totals[kind] > 0)
    .map((kind) => `${count(totals[kind])} ${kind}`)
  return parts.length === 0 ? lines : `${lines}: ${parts.join(", ")}`
}

export function volumeCaption(from: string, to: string, countedFrom?: string) {
  if (countedFrom !== undefined) {
    return `Volume since ${zonedDateTime(countedFrom, undefined).slice(0, 16)}`
  }
  const phrase = rangePhrase(from, to)
  const words = phrase.startsWith("in the range") ? "in this range" : phrase
  return `Volume ${words}`
}

export function tickPlacement(
  index: number,
  bucketCount: number
): { shift: string; edge: { left: string } | { right: string } } {
  if (index === 0) return { shift: "translate-x-0", edge: { left: "0%" } }
  if (index === bucketCount - 1) {
    return { shift: "translate-x-0", edge: { right: "0%" } }
  }
  return {
    shift: "-translate-x-1/2",
    edge: { left: `${(index / bucketCount) * 100}%` },
  }
}

export function uncountedBuckets(
  volume: Pick<LogVolume, "buckets" | "counted_from">
): number {
  if (volume.counted_from === undefined) return 0
  const countedFrom = Date.parse(volume.counted_from)
  const first = volume.buckets.findIndex(
    (bucket) => Date.parse(bucket.start) >= countedFrom
  )
  return first === -1 ? volume.buckets.length : first
}

export function partialVolumeText(countedFrom: string, empty: boolean) {
  const since = zonedDateTime(countedFrom, undefined).slice(0, 16)
  return empty
    ? "The datasource ran out of time before it counted any lines, so the bars are empty. The lines below are not affected."
    : `The datasource ran out of time, so only the lines since ${since} are counted; the shaded bars before it are not counted.`
}
