import { useEffect, useRef, useState } from "react"
import { useQueryClient, type QueryClient } from "@tanstack/react-query"
import { useRouter } from "@tanstack/react-router"
import { toast } from "sonner"

import { ApiError } from "@/api/errors"
import { dashboardKeys, proposalKeys, threadKeys } from "@/api/keys"
import { closeWhileCached } from "@/lib/page-cache"
import { catchUpWithSession, followSession } from "@/lib/session-sync"
import { apiBase } from "@/lib/workspace-base"
import { holdPageStream } from "@/live/page-stream"

import { panelRequestLimiter } from "../limiter"
import { latestDashboardQuery, type DashboardEnvelope } from "../queries"
import {
  dashboardRouteId,
  searchFromState,
  validateDashboardSearch,
} from "../search"
import { useDeletedDashboards } from "./deleted-store"
import { parseEvent, type DashboardEvent } from "./events"
import { useLiveDashboardStreams } from "./live-streams"
import {
  afterClosed,
  backoffDelay,
  goneOutcome,
  reconnectingGraceMs,
  shouldCheckDashboard,
} from "./reconnect"

export type LiveStatus = "connecting" | "live" | "reconnecting"

function versionToastId(dashboardId: string, version: number): string {
  return `version-${dashboardId}-${version}`
}

const eventNames = [
  "ready",
  "resync",
  "role.changed",
  "version.created",
  "dashboard.deleted",
  "dashboard.moved",
  "comment.created",
  "comment.updated",
  "revision.updated",
  "proposal.updated",
] as const

const hiddenGraceMs = 15_000

function cachedLatestVersion(
  queryClient: QueryClient,
  dashboardId: string
): number | undefined {
  return queryClient.getQueryData<DashboardEnvelope>(
    dashboardKeys.latest(dashboardId)
  )?.version.version
}

function describeVersion(event: { summary: string; authorName: string }) {
  if (event.summary && event.authorName) {
    return `${event.summary} by ${event.authorName}`
  }
  return event.summary || (event.authorName ? `By ${event.authorName}` : "")
}

export function useDashboardEvents(
  dashboardId: string,
  {
    pinnedVersion,
    toastVersions = true,
  }: { pinnedVersion?: number | undefined; toastVersions?: boolean }
): { status: LiveStatus } {
  const queryClient = useQueryClient()
  const router = useRouter()
  const [reported, setReported] = useState<{
    dashboardId: string
    status: LiveStatus
  }>({ dashboardId, status: "connecting" })

  const latest = useRef({ pinnedVersion, toastVersions, router })
  useEffect(() => {
    latest.current = { pinnedVersion, toastVersions, router }
  })

  useEffect(() => {
    const url = `${apiBase}/dashboards/${encodeURIComponent(dashboardId)}/events`
    let source: EventSource | undefined
    let disposed = false
    let suspended = false
    let readyCount = 0
    let checkedSinceReady = true
    let attempt = 0
    let retryTimer: ReturnType<typeof setTimeout> | undefined
    let hiddenTimer: ReturnType<typeof setTimeout> | undefined
    let reconnectingTimer: ReturnType<typeof setTimeout> | undefined
    let current: LiveStatus = "connecting"
    const toastIds = new Set<string>()
    let releaseConnection: (() => void) | undefined

    const setLive = (live: boolean) =>
      useLiveDashboardStreams.getState().setLive(dashboardId, live)
    const releaseUnlessStreaming = () => {
      if (source !== undefined) return
      releaseConnection?.()
      releaseConnection = undefined
    }
    const report = (status: LiveStatus) => {
      clearTimeout(reconnectingTimer)
      reconnectingTimer = undefined
      current = status
      setReported({ dashboardId, status })
    }
    const reportReconnecting = () => {
      if (current === "reconnecting" || reconnectingTimer !== undefined) return
      reconnectingTimer = setTimeout(
        () => report("reconnecting"),
        reconnectingGraceMs
      )
    }
    const invalidate = (...keys: (readonly unknown[])[]) => {
      for (const queryKey of keys) {
        void queryClient.invalidateQueries({ queryKey })
      }
    }
    const threads = threadKeys.list(`dashboard:${dashboardId}`)
    const refetchAll = () =>
      invalidate(
        dashboardKeys.latest(dashboardId),
        dashboardKeys.history(dashboardId),
        threads,
        dashboardKeys.revisions(dashboardId),
        proposalKeys.all
      )

    function onVersionCreated(
      event: Extract<DashboardEvent, { type: "version.created" }>
    ) {
      const cached = cachedLatestVersion(queryClient, dashboardId)
      if (cached !== undefined && event.version <= cached) return
      invalidate(
        dashboardKeys.latest(dashboardId),
        dashboardKeys.history(dashboardId),
        dashboardKeys.list(),
        dashboardKeys.panels(dashboardId, event.version)
      )
      const saving = queryClient.isMutating({
        mutationKey: dashboardKeys.saves(dashboardId),
      })
      if (saving > 0 || !latest.current.toastVersions) return
      const description = describeVersion(event) || undefined
      const pinned = latest.current.pinnedVersion
      const id = versionToastId(dashboardId, event.version)
      if (pinned === undefined) {
        toastIds.add(id)
        toast(`Updated to version ${event.version}`, { id, description })
        return
      }
      if (event.version <= pinned) return
      toastIds.add(id)
      toast(`Version ${event.version} is available`, {
        id,
        description,
        action: {
          label: "View latest",
          onClick: viewLatest,
        },
      })
    }

    function viewLatest() {
      const router = latest.current.router
      const here = router.state.matches.find(
        (match) =>
          match.routeId === dashboardRouteId &&
          match.params.dashboardId === dashboardId
      )
      void router.navigate({
        to: "/d/$dashboardId/{-$slug}",
        params: (previous) => ({
          dashboardId,
          slug: here ? previous.slug : undefined,
        }),
        search: (previous: Record<string, unknown>) =>
          here
            ? searchFromState({
                ...validateDashboardSearch(previous),
                version: undefined,
              })
            : {},
      })
    }

    function handle(event: DashboardEvent) {
      switch (event.type) {
        case "ready": {
          attempt = 0
          readyCount++
          checkedSinceReady = false
          report("live")
          setLive(true)
          const cached = cachedLatestVersion(queryClient, dashboardId)
          const behind = cached !== undefined && cached < event.latestVersion
          const reconnected = readyCount > 1
          if (behind || reconnected) {
            invalidate(
              dashboardKeys.latest(dashboardId),
              dashboardKeys.list(),
              dashboardKeys.history(dashboardId)
            )
          }
          if (reconnected) {
            invalidate(
              threads,
              dashboardKeys.revisions(dashboardId),
              proposalKeys.all
            )
          }
          return
        }
        case "resync":
          refetchAll()
          return
        case "role.changed":
          catchUpWithSession(latest.current.router, queryClient)
          return
        case "version.created":
          onVersionCreated(event)
          return
        case "dashboard.deleted":
          if (
            queryClient.isMutating({
              mutationKey: dashboardKeys.deletes(dashboardId),
            }) > 0
          ) {
            return
          }
          toast(
            event.authorName
              ? `${event.authorName} deleted this dashboard`
              : "This dashboard was deleted",
            { id: `deleted-${dashboardId}` }
          )
          void checkDashboard({ deletedBy: event.authorName })
          return
        case "dashboard.moved":
          invalidate(dashboardKeys.latest(dashboardId), dashboardKeys.list())
          return
        case "comment.created":
        case "comment.updated":
          invalidate(threads)
          return
        case "revision.updated":
          invalidate(
            dashboardKeys.revisions(dashboardId),
            threads,
            dashboardKeys.latest(dashboardId)
          )
          return
        case "proposal.updated":
          invalidate(proposalKeys.all, dashboardKeys.latest(dashboardId))
          return
      }
    }

    async function checkDashboard(announced?: {
      deletedBy: string
    }): Promise<"gone" | "kept"> {
      try {
        await queryClient.query({
          ...latestDashboardQuery(queryClient, dashboardId),
          staleTime: 0,
          retry: false,
        })
        return "kept"
      } catch (error) {
        if (disposed) return "gone"
        if (!(error instanceof ApiError)) return "kept"
        const outcome = goneOutcome(error, announced !== undefined)
        if (outcome === "keep") return "kept"
        if (outcome === "deleted") {
          useDeletedDashboards
            .getState()
            .markDeleted(dashboardId, announced?.deletedBy ?? "")
          return "gone"
        }
        queryClient.removeQueries({
          queryKey: dashboardKeys.latest(dashboardId),
          exact: true,
        })
        void latest.current.router.invalidate()
        return "gone"
      }
    }

    function checkOnceAfterDrop() {
      if (checkedSinceReady) return
      checkedSinceReady = true
      void checkDashboard()
    }

    async function recover() {
      reportReconnecting()
      const authenticated = await followSession(
        latest.current.router,
        queryClient
      ).then(
        (session) => session.authenticated,
        () => true
      )
      if (disposed || suspended) return
      if (!authenticated) {
        void latest.current.router.invalidate()
        return
      }
      const delay = backoffDelay(attempt)
      attempt++
      if (shouldCheckDashboard(attempt)) void checkDashboard()
      retryTimer = setTimeout(() => {
        retryTimer = undefined
        open()
      }, delay)
    }

    function continueAfterClosed(data: string) {
      const next = afterClosed(data)
      if (next === "reopen") {
        open()
        return
      }
      if (next === "retry") {
        void recover()
        return
      }
      checkedSinceReady = true
      void checkDashboard().then((dashboard) => {
        if (dashboard === "kept" && !disposed) void recover()
      })
    }

    function open() {
      if (disposed || suspended || source) return
      releaseConnection ??= panelRequestLimiter.reserve()
      const stream = new EventSource(url)
      source = stream
      for (const name of eventNames) {
        stream.addEventListener(name, (message) => {
          if (source !== stream) return
          const event = parseEvent(name, messageData(message))
          if (event) handle(event)
        })
      }
      stream.addEventListener("closed", (message) => {
        if (source !== stream) return
        setLive(false)
        stream.close()
        source = undefined
        continueAfterClosed(messageData(message))
        releaseUnlessStreaming()
      })
      stream.onerror = () => {
        if (source !== stream) return
        setLive(false)
        checkOnceAfterDrop()
        if (stream.readyState === EventSource.CONNECTING) {
          reportReconnecting()
          return
        }
        stream.close()
        source = undefined
        releaseUnlessStreaming()
        void recover()
      }
    }

    function suspend() {
      suspended = true
      setLive(false)
      clearTimeout(retryTimer)
      retryTimer = undefined
      source?.close()
      source = undefined
      releaseUnlessStreaming()
      report("connecting")
    }

    function onVisibilityChange() {
      if (document.hidden) {
        hiddenTimer ??= setTimeout(() => {
          hiddenTimer = undefined
          suspend()
        }, hiddenGraceMs)
        return
      }
      clearTimeout(hiddenTimer)
      hiddenTimer = undefined
      if (suspended) {
        suspended = false
        attempt = 0
        report("connecting")
        open()
      }
    }

    document.addEventListener("visibilitychange", onVisibilityChange)
    const stopWatchingCache = closeWhileCached(suspend, onVisibilityChange)
    const releasePageStream = holdPageStream()
    if (document.hidden) onVisibilityChange()
    open()

    return () => {
      disposed = true
      setLive(false)
      document.removeEventListener("visibilitychange", onVisibilityChange)
      stopWatchingCache()
      releasePageStream()
      clearTimeout(retryTimer)
      clearTimeout(hiddenTimer)
      clearTimeout(reconnectingTimer)
      source?.close()
      source = undefined
      releaseUnlessStreaming()
      for (const id of toastIds) toast.dismiss(id)
    }
  }, [dashboardId, queryClient])

  const deleted = useDeletedDashboards(
    (state) => state.deletedBy[dashboardId] !== undefined
  )
  const draftHeld = useDeletedDashboards(
    (state) => state.heldDrafts[dashboardId] === true
  )
  useEffect(() => {
    if (!deleted || draftHeld) return
    queryClient.removeQueries({
      queryKey: dashboardKeys.latest(dashboardId),
      exact: true,
    })
    void latest.current.router.invalidate()
  }, [deleted, draftHeld, dashboardId, queryClient])

  return {
    status:
      reported.dashboardId === dashboardId ? reported.status : "connecting",
  }
}

function messageData(message: Event): string {
  return message instanceof MessageEvent && typeof message.data === "string"
    ? message.data
    : ""
}
