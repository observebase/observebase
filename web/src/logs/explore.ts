import {
  keepPreviousData,
  onlineManager,
  queryOptions,
  type FetchStatus,
} from "@tanstack/react-query"

import { api } from "@/api/client"
import {
  ApiError,
  failedQueryText,
  isRetryable,
  NetworkError,
  unreachableText,
  unwrap,
} from "@/api/errors"
import { exploreKeys, type ExploreParams } from "@/api/keys"
import { panelRequestLimiter } from "@/dashboards/limiter"
import type { PanelDataResponse } from "@/dashboards/queries"
import { requestZone } from "@/lib/time"

export const offlineText =
  "You are offline. The query runs when the connection is back."

function exploreRequest(
  uid: string,
  {
    query,
    kind,
    from,
    to,
    limit,
    maxDataPoints,
    pageSize,
    page,
    cursor,
    sort,
    asWritten,
  }: ExploreParams,
  signal?: AbortSignal
): Promise<PanelDataResponse> {
  const timezone = requestZone("browser")
  return panelRequestLimiter.run(
    () =>
      api
        .POST("/datasources/{uid}/query", {
          params: { path: { uid } },
          body: {
            query,
            kind,
            from,
            to,
            ...(timezone !== undefined && { timezone }),
            ...(limit !== undefined && pageSize === undefined && { limit }),
            ...(pageSize !== undefined && { page_size: pageSize }),
            ...(page !== undefined && { page }),
            ...(cursor !== undefined && { cursor }),
            ...(sort !== undefined && { sort }),
            ...(asWritten === true && { as_written: true }),
            ...(maxDataPoints !== undefined && {
              max_data_points: maxDataPoints,
            }),
          },
          ...(signal === undefined ? {} : { signal }),
        })
        .then(unwrap),
    signal
  )
}

export function exploreQuery(uid: string, params: ExploreParams) {
  return queryOptions({
    queryKey: exploreKeys.query(uid, params),
    queryFn: ({ signal }) => exploreRequest(uid, params, signal),
    staleTime: 0,
    gcTime: 60_000,
    retry: (count, error) => count < 1 && isRetryable(error),
    placeholderData: keepPreviousData,
    refetchOnWindowFocus: false,
  })
}

type QueryProgress = {
  error: unknown
  failureReason: unknown
  fetchStatus: FetchStatus
}

export function waitsOffline(query: Pick<QueryProgress, "fetchStatus">) {
  return query.fetchStatus === "paused" && !onlineManager.isOnline()
}

export function shownError(query: QueryProgress): unknown {
  if (query.error !== null) return query.error
  return query.fetchStatus === "paused" && onlineManager.isOnline()
    ? query.failureReason
    : null
}

const unavailablePrefix = /^datasource unavailable:\s*/i

export function sourceUnavailable(error: unknown): error is ApiError {
  return error instanceof ApiError && error.code === "datasource_unavailable"
}

export function exploreErrorText(error: unknown, source?: string): string {
  if (source !== undefined && sourceUnavailable(error)) {
    const cause = error.message.replace(unavailablePrefix, "")
    return cause === ""
      ? `${source} did not answer.`
      : `${source} did not answer (${cause}).`
  }
  if (error instanceof ApiError) return failedQueryText(error)
  if (error instanceof NetworkError) {
    return onlineManager.isOnline() ? unreachableText : offlineText
  }
  return "The query failed. Try again."
}

export function timedOut(error: unknown): boolean {
  return error instanceof ApiError && error.code === "query_timeout"
}

export function retryHelps(error: unknown): boolean {
  if (error instanceof NetworkError) return true
  return (
    error instanceof ApiError && (error.status === 429 || error.status >= 500)
  )
}

export function failedNote(where: string): string {
  return `The query failed, see ${where}.`
}
