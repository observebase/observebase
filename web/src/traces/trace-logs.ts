import { queryOptions } from "@tanstack/react-query"

import { api } from "@/api/client"
import { ApiError, isRetryable, unwrap } from "@/api/errors"
import { exploreKeys, type TraceLogsParams } from "@/api/keys"
import { auditDatasourceUid } from "@/audit/audit-source"
import { panelRequestLimiter } from "@/dashboards/limiter"
import type { PanelDataResponse, WireFrame } from "@/dashboards/queries"
import type { DatasourceStatus } from "@/datasources/queries"
import { cellText } from "@/logs/cell-text"
import { requestZone } from "@/lib/time"
import { workspaceKey } from "@/lib/workspace-base"
import { clickhouseLogsQuery, lokiAllStreams } from "@/logs/context-query"
import { rowTime } from "@/logs/frames"
import { isSearchFamily, type LogsSearch } from "@/logs/search"
import { matcherInsert } from "@/panel-editor/insert-text"

export type TraceLogsWindow = { from: string; to: string }

export type TraceLogLine = { time: number | null; body: string }

const storageKey = workspaceKey("observebase-trace-logs-datasource")
const logsTypes = new Set(["loki", "clickhouse", "elasticsearch", "opensearch"])
const paddingMs = 60_000
const lineLimit = 500
const bodyNames = new Set(["body", "message", "msg", "line", "log"])

const traceLogsDeadlineMs = 15_000
const deadlineMessage =
  "The logs datasource did not answer in time. Try again, or open the logs page and narrow the time range."

export async function withDeadline<T>(
  run: (signal: AbortSignal) => Promise<T>,
  signal: AbortSignal | undefined,
  deadlineMs: number
): Promise<T> {
  const deadline = new AbortController()
  const timer = setTimeout(() => deadline.abort(), deadlineMs)
  const combined = signal
    ? AbortSignal.any([signal, deadline.signal])
    : deadline.signal
  try {
    return await run(combined)
  } catch (error) {
    if (deadline.signal.aborted && !signal?.aborted) {
      throw new ApiError(504, "query_timeout", deadlineMessage)
    }
    throw error
  } finally {
    clearTimeout(timer)
  }
}

function traceLogsRequest(
  uid: string,
  { traceId, spanId, service, from, to, limit }: TraceLogsParams,
  signal?: AbortSignal
): Promise<PanelDataResponse> {
  const timezone = requestZone("browser")
  return withDeadline(
    (deadlineSignal) =>
      panelRequestLimiter.run(
        () =>
          api
            .POST("/datasources/{uid}/trace-logs", {
              params: { path: { uid } },
              body: {
                trace_id: traceId,
                ...(spanId !== undefined && { span_id: spanId }),
                ...(service !== undefined && service !== "" && { service }),
                from,
                to,
                ...(timezone !== undefined && { timezone }),
                ...(limit !== undefined && { limit }),
              },
              signal: deadlineSignal,
            })
            .then(unwrap),
        deadlineSignal
      ),
    signal,
    traceLogsDeadlineMs
  )
}

export function traceLogsQuery(
  uid: string,
  {
    spanId,
    service,
    limit,
    ...range
  }: Omit<TraceLogsParams, "spanId" | "service" | "limit"> & {
    spanId?: string | undefined
    service?: string | undefined
    limit?: number | undefined
  }
) {
  const params: TraceLogsParams = {
    ...range,
    ...(spanId === undefined ? {} : { spanId }),
    ...(service === undefined ? {} : { service }),
    ...(limit === undefined ? {} : { limit }),
  }
  return queryOptions({
    queryKey: exploreKeys.traceLogs(uid, params),
    queryFn: ({ signal }) => traceLogsRequest(uid, params, signal),
    staleTime: 60_000,
    retry: (count, error) => count < 1 && isRetryable(error),
    refetchOnWindowFocus: false,
  })
}

export function logsDatasourceCandidates(
  all: readonly DatasourceStatus[]
): DatasourceStatus[] {
  return all.filter(
    (datasource) =>
      logsTypes.has(datasource.type) && datasource.uid !== auditDatasourceUid
  )
}

function storedLogsDatasource(): string | null {
  try {
    return localStorage.getItem(storageKey)
  } catch {
    return null
  }
}

export function rememberLogsDatasource(uid: string): void {
  try {
    localStorage.setItem(storageKey, uid)
  } catch {
    return
  }
}

function sameFamilyType(traceType: string | undefined): string {
  return traceType === "clickhouse" ? "clickhouse" : "loki"
}

export function logsDatasourceFor(
  traceUid: string,
  all: readonly DatasourceStatus[]
): DatasourceStatus | null {
  const candidates = logsDatasourceCandidates(all)
  const [first] = candidates
  if (first === undefined) return null
  if (candidates.length === 1) return first
  const stored = storedLogsDatasource()
  const remembered = candidates.find((candidate) => candidate.uid === stored)
  if (remembered) return remembered
  const traceType = all.find((datasource) => datasource.uid === traceUid)?.type
  const wanted = sameFamilyType(traceType)
  return candidates.find((candidate) => candidate.type === wanted) ?? first
}

export function traceLogsWindow(
  start: number,
  duration: number
): TraceLogsWindow {
  return {
    from: String(Math.floor(start - paddingMs)),
    to: String(Math.ceil(start + duration + paddingMs)),
  }
}

function lokiTraceQuery(traceId: string, spanId: string | undefined): string {
  const filters = [matcherInsert("loki", "trace_id", traceId)]
  if (spanId !== undefined)
    filters.push(matcherInsert("loki", "span_id", spanId))
  return [lokiAllStreams, ...filters].join(" | ")
}

function clickhouseTraceQuery(
  traceId: string,
  spanId: string | undefined
): string {
  const conditions = [matcherInsert("clickhouse", "TraceId", traceId)]
  if (spanId !== undefined) {
    conditions.push(matcherInsert("clickhouse", "SpanId", spanId))
  }
  return clickhouseLogsQuery(conditions)
}

export function traceLogsSearch(
  type: string,
  traceId: string,
  window: TraceLogsWindow,
  spanId?: string
): LogsSearch {
  return {
    q:
      type === "clickhouse"
        ? clickhouseTraceQuery(traceId, spanId)
        : lokiTraceQuery(traceId, spanId),
    from: window.from,
    to: window.to,
  }
}

function bodyField(frame: WireFrame) {
  return (
    frame.fields.find((field) => bodyNames.has(field.name.toLowerCase())) ??
    frame.fields.find((field) => field.type === "string")
  )
}

export function traceLogLines(frames: readonly WireFrame[]): TraceLogLine[] {
  const lines: TraceLogLine[] = []
  for (const frame of frames) {
    const body = bodyField(frame)
    const rows = Math.max(
      0,
      ...frame.fields.map((field) => field.values.length)
    )
    for (let row = 0; row < rows; row++) {
      lines.push({
        time: rowTime(frame, row),
        body: cellText(body?.values[row]),
      })
    }
  }
  return lines.sort((a, b) => (a.time ?? 0) - (b.time ?? 0))
}

export const truncationNote = `Showing the newest ${lineLimit} lines.`

export function previewTime(ms: number | null): string {
  if (ms === null) return "-"
  const date = new Date(ms)
  const seconds = String(date.getUTCSeconds()).padStart(2, "0")
  const millis = String(date.getUTCMilliseconds()).padStart(3, "0")
  return `${seconds}.${millis}`
}

export function opensLogsPage(type: string): boolean {
  return !isSearchFamily(type)
}

const minLogsBodyHeight = 320

export function logsBodyHeight(measured: number): number {
  return Math.max(measured, minLogsBodyHeight)
}
