import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useState,
} from "react"
import { useQuery, type UseQueryResult } from "@tanstack/react-query"

import type { ExploreParams } from "@/api/keys"
import type { InputMode } from "@/ask/input-mode"
import type { PanelDataResponse } from "@/dashboards/queries"
import type { TimeRangeValue } from "@/dashboards/time-range-picker"
import type { DatasourceStatus } from "@/datasources/queries"
import {
  defaultPageSize,
  lastReachablePage,
  pagesByOffset,
  type PageSize,
} from "@/lib/paging"
import { requestZone, resolveTime } from "@/lib/time"
import { usePageCursors } from "@/lib/use-page-cursors"
import type { LogLevelKind } from "@/panels/logs/logs-model"
import type { LogSelection } from "@/panels/logs/logs-panel"

import { exploreQuery } from "./explore"
import type { ShownLevels } from "./levels"
import { sortsRangeOldestFirst, type LogsSearch } from "./search"
import type { useLiveTail } from "./use-live-tail"

function serverTimeSort(
  type: string,
  order: LogsSearch["order"]
): string | undefined {
  return sortsRangeOldestFirst(type) && order === "oldest"
    ? "Timestamp"
    : undefined
}

const unroundedNow = /^now(?:[+-][0-9]+[smhdwMy])?$/

function pinnedTime(value: string, at: number): string {
  if (!unroundedNow.test(value)) return value
  const zone = requestZone("browser")
  const time = resolveTime(value, at, false, zone === undefined ? {} : { zone })
  return Number.isNaN(time) ? value : String(time)
}

function pinnedRange(range: TimeRangeValue, at: number): TimeRangeValue {
  return { from: pinnedTime(range.from, at), to: pinnedTime(range.to, at) }
}

function useReadMoment(scope: string): [number, (at: number) => void] {
  const [moment, setMoment] = useState(() => ({ scope, at: Date.now() }))
  if (moment.scope !== scope) setMoment(() => ({ scope, at: Date.now() }))
  const renew = useCallback((at: number) => setMoment({ scope, at }), [scope])
  return [moment.at, renew]
}

function logsPageParams({
  query,
  range,
  pageSize,
  page,
  cursor,
  sort,
}: {
  query: string
  range: TimeRangeValue
  pageSize: PageSize
  page: number
  cursor: string | undefined
  sort: string | undefined
}): ExploreParams {
  return {
    query,
    kind: "instant",
    from: range.from,
    to: range.to,
    pageSize,
    page,
    ...(cursor !== undefined && { cursor }),
    ...(sort !== undefined && { sort }),
  }
}

export type LogsPaging = {
  page: number
  pageSize: PageSize
  lostPage: number | null
}

export function useLogsResults({
  datasource,
  query,
  search,
  range,
  update,
}: {
  datasource: Pick<DatasourceStatus, "uid" | "type">
  query: string | undefined
  search: LogsSearch
  range: TimeRangeValue
  update: (next: Partial<LogsSearch>, options?: { replace?: boolean }) => void
}): {
  results: UseQueryResult<PanelDataResponse>
  paging: LogsPaging
  rerun: () => void
} {
  const byOffset = pagesByOffset(datasource.type)
  const pageSize = search.page_size ?? defaultPageSize
  const sort = serverTimeSort(datasource.type, search.order)
  const scope = JSON.stringify([
    datasource.uid,
    query,
    range.from,
    range.to,
    pageSize,
    sort,
  ])
  const cursors = usePageCursors(scope, byOffset)
  const [readAt, renewReadAt] = useReadMoment(scope)
  const pinned = pinnedRange(range, readAt)
  const requested = search.page ?? 1
  const page = cursors.reachable(requested)
    ? Math.min(requested, lastReachablePage(datasource.type, pageSize))
    : 1
  const results = useQuery({
    ...exploreQuery(
      datasource.uid,
      logsPageParams({
        query: query ?? "",
        range: pinned,
        pageSize,
        page,
        cursor: byOffset ? undefined : cursors.cursorFor(page),
        sort,
      })
    ),
    enabled: query !== undefined,
  })
  const [lost, setLost] = useState<{
    scope: string
    page: number
    landed: number
  } | null>(null)
  if (page !== requested && lost?.scope !== scope) {
    setLost({ scope, page: requested, landed: page })
  } else if (page === requested && lost !== null && requested !== lost.landed) {
    setLost(null)
  }
  const fresh =
    results.data !== undefined && !results.isPlaceholderData
      ? results.data
      : undefined
  const freshPage = fresh?.meta.page?.page
  const nextCursor = fresh?.meta.page?.next
  const { remember } = cursors

  useEffect(() => {
    if (page !== requested) {
      update({ page: page === 1 ? undefined : page }, { replace: true })
    }
  }, [page, requested, update])

  useEffect(() => {
    if (freshPage !== undefined) remember(freshPage, nextCursor)
  }, [freshPage, nextCursor, remember])

  const rerun = () => {
    const at = Date.now()
    const next = pinnedRange(range, at)
    if (next.from === pinned.from && next.to === pinned.to) {
      void results.refetch()
    } else {
      renewReadAt(at)
    }
  }

  return {
    results,
    rerun,
    paging: {
      page,
      pageSize,
      lostPage: lost?.scope === scope ? lost.page : null,
    },
  }
}

export type DetailTab = "table" | "json" | "context"

type LogDetailState = {
  selection: LogSelection | null
  tab: DetailTab
  drawerId: string
  select: (selection: LogSelection | null, tab?: DetailTab) => void
  setTab: (tab: DetailTab) => void
}

export type LogsWorkspace = {
  datasource: DatasourceStatus
  search: LogsSearch
  effectiveQuery: string | undefined
  update: (next: Partial<LogsSearch>, options?: { replace?: boolean }) => void
  draft: string
  setDraft: (text: string) => void
  run: (text?: string, asked?: string, alongside?: Partial<LogsSearch>) => void
  range: TimeRangeValue
  results: UseQueryResult<PanelDataResponse>
  paging: LogsPaging
  tail: ReturnType<typeof useLiveTail> & {
    on: boolean
    shown: boolean
    start: () => void
    stop: () => void
    leave: () => void
  }
  mode: InputMode
  setMode: (mode: InputMode, remember?: boolean) => void
  announce: (text: string) => void
  focusQuery: () => void
  registerQueryFocus: (focus: () => void) => void
  labels: { open: boolean; setOpen: (open: boolean) => void }
  levels: {
    shown: ShownLevels
    hidden: ReadonlySet<LogLevelKind>
    pick: (kind: LogLevelKind, additive: boolean) => void
    clear: () => void
  }
  detail: LogDetailState
}

export const LogsWorkspaceContext = createContext<LogsWorkspace | null>(null)

export function useLogsWorkspace(): LogsWorkspace {
  const workspace = useContext(LogsWorkspaceContext)
  if (workspace === null) {
    throw new Error("useLogsWorkspace needs a LogsWorkspaceContext provider")
  }
  return workspace
}
