import type { WireFrame } from "@/dashboards/queries"
import { abbreviateTimeUnits, formatValue } from "@/lib/units"
import { cellText } from "@/logs/cell-text"

export type TraceRow = {
  traceId: string
  start: number | null
  service: string
  span: string
  durationMs: number | null
  spans: number | null
  errors: number | null
  matching?: number | null
  incomplete?: boolean
}

const missingRootName = "<root span not yet received>"

function column(frame: WireFrame, name: string) {
  const wanted = name.toLowerCase()
  return frame.fields.find((field) => field.name.toLowerCase() === wanted)
}

function numberAt(values: unknown[] | undefined, row: number): number | null {
  const value = values?.[row]
  if (typeof value === "number" && Number.isFinite(value)) return value
  if (typeof value === "string" && value.trim() !== "") {
    const parsed = Number(value)
    return Number.isFinite(parsed) ? parsed : null
  }
  return null
}

function textAt(values: unknown[] | undefined, row: number): string {
  return cellText(values?.[row])
}

export function traceRows(frames: readonly WireFrame[]): TraceRow[] {
  const rows: TraceRow[] = []
  for (const frame of frames) {
    const ids = column(frame, "TraceId")
    if (!ids) continue
    const start = column(frame, "StartTime")?.values
    const service = column(frame, "ServiceName")?.values
    const span = column(frame, "SpanName")?.values
    const duration = column(frame, "Duration")?.values
    const spans = column(frame, "Spans")?.values
    const errors = column(frame, "Errors")?.values
    const matching = column(frame, "Matching")?.values
    for (let row = 0; row < ids.values.length; row++) {
      const traceId = textAt(ids.values, row)
      if (traceId === "") continue
      const ns = numberAt(duration, row)
      const rootService = textAt(service, row)
      const rootSpan = textAt(span, row)
      const incomplete =
        rootService === missingRootName || rootSpan === missingRootName
      rows.push({
        traceId,
        start: numberAt(start, row),
        service: rootService,
        span: rootSpan,
        durationMs: ns === null || incomplete ? null : ns / 1e6,
        ...(incomplete && { incomplete }),
        spans: numberAt(spans, row),
        errors: numberAt(errors, row),
        matching: numberAt(matching, row),
      })
    }
  }
  return rows
}

export function hasErrorCounts(rows: readonly TraceRow[]): boolean {
  return rows.length > 0 && rows.every((row) => row.errors !== null)
}

export function hasSpanCounts(rows: readonly TraceRow[]): boolean {
  return rows.length > 0 && rows.every((row) => row.spans !== null)
}

export function countText(count: number, noun: string): string {
  return `${count.toLocaleString("en")} ${noun}${count === 1 ? "" : "s"}`
}

export function durationText(ms: number | null): string {
  return ms === null ? "-" : abbreviateTimeUnits(formatValue(ms, "ms"))
}

export function rowDurationText(row: TraceRow): string {
  return row.incomplete === true ? "Incomplete" : durationText(row.durationMs)
}

export function openTraceLabel(row: TraceRow): string {
  const parts = [`Open trace ${row.traceId.slice(0, 8)}`]
  if (row.span !== "") parts.push(row.span)
  if (row.durationMs !== null) {
    parts.push(`${(row.durationMs / 1000).toFixed(2)} seconds`)
  } else if (row.incomplete === true) {
    parts.push("incomplete trace")
  }
  return parts.join(", ")
}

export type TraceSortKey =
  "start" | "service" | "span" | "duration" | "spans" | "errors"
type TraceSortDirection = "ascending" | "descending"
export type TraceSort = { key: TraceSortKey; direction: TraceSortDirection }

export const defaultTraceSort: TraceSort = {
  key: "duration",
  direction: "descending",
}

const sortValues: Record<
  TraceSortKey,
  (row: TraceRow) => number | string | null
> = {
  start: (row) => row.start,
  service: (row) => row.service || null,
  span: (row) => row.span || null,
  duration: (row) => row.durationMs,
  spans: (row) => row.spans,
  errors: (row) => row.errors,
}

function compareValues(a: number | string, b: number | string): number {
  if (typeof a === "string" || typeof b === "string") {
    return String(a).localeCompare(String(b))
  }
  return a - b
}

export function sortTraceRows(
  rows: readonly TraceRow[],
  sort: TraceSort | null
): TraceRow[] {
  if (sort === null) return [...rows]
  const valueOf = sortValues[sort.key]
  const sign = sort.direction === "ascending" ? 1 : -1
  return [...rows].sort((a, b) => {
    const left = valueOf(a)
    const right = valueOf(b)
    if (left === null) return right === null ? 0 : 1
    if (right === null) return -1
    return compareValues(left, right) * sign
  })
}

const sortKeys: readonly TraceSortKey[] = [
  "start",
  "service",
  "span",
  "duration",
  "spans",
  "errors",
]

const clearedSortText = "none"

const sortColumns: Record<TraceSortKey, string> = {
  start: "StartTime",
  service: "ServiceName",
  span: "SpanName",
  duration: "Duration",
  spans: "Spans",
  errors: "Errors",
}

function sameSort(a: TraceSort | null, b: TraceSort | null): boolean {
  return a?.key === b?.key && a?.direction === b?.direction
}

export function decodeSort(text: string | undefined): TraceSort | null {
  if (text === undefined) return defaultTraceSort
  if (text === clearedSortText) return null
  const descending = text.startsWith("-")
  const key = sortKeys.find((candidate) => candidate === text.replace("-", ""))
  if (key === undefined) return defaultTraceSort
  return { key, direction: descending ? "descending" : "ascending" }
}

export function encodeSort(sort: TraceSort | null): string | undefined {
  if (sameSort(sort, defaultTraceSort)) return undefined
  if (sort === null) return clearedSortText
  return `${sort.direction === "descending" ? "-" : ""}${sort.key}`
}

export function isSortText(text: string): boolean {
  return (
    text === clearedSortText ||
    sortKeys.some((key) => text === key || text === `-${key}`)
  )
}

export function pageSortParam(sort: TraceSort | null): string | undefined {
  if (sort === null) return undefined
  return `${sort.direction === "descending" ? "-" : ""}${sortColumns[sort.key]}`
}

function firstDirection(key: TraceSortKey): TraceSortDirection {
  return key === "duration" ? "descending" : "ascending"
}

export function nextSort(
  current: TraceSort | null,
  key: TraceSortKey
): TraceSort | null {
  const first = firstDirection(key)
  if (current?.key !== key) return { key, direction: first }
  if (current.direction !== first) return null
  return {
    key,
    direction: first === "ascending" ? "descending" : "ascending",
  }
}

const sortHints: Record<TraceSortKey, [string, string]> = {
  start: ["Oldest first.", "Newest first."],
  service: ["Root service A to Z.", "Root service Z to A."],
  span: ["Root span A to Z.", "Root span Z to A."],
  duration: ["Fastest first.", "Slowest first."],
  spans: ["Fewest spans first.", "Most spans first."],
  errors: ["Fewest errors first.", "Most errors first."],
}

export type ListOrder = { text: string; newest: boolean }

const newestSort: TraceSort = { key: "start", direction: "descending" }

export function listOrder(sort: TraceSort | null): ListOrder {
  const effective = sort ?? newestSort
  const [ascending, descending] = sortHints[effective.key]
  const hint = effective.direction === "ascending" ? ascending : descending
  return {
    text: lowerFirst(hint),
    newest: effective.key === "start" && effective.direction === "descending",
  }
}

function lowerFirst(hint: string): string {
  return hint.slice(0, 1).toLowerCase() + hint.slice(1, -1)
}

export function percentile(
  values: readonly number[],
  p: number
): number | null {
  if (values.length === 0) return null
  const sorted = [...values].sort((a, b) => a - b)
  const rank = Math.min(
    sorted.length,
    Math.max(1, Math.ceil((p / 100) * sorted.length))
  )
  return sorted[rank - 1] ?? null
}
