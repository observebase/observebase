import { useEffect, useId, useRef, useState } from "react"
import { Link, useLocation, useRouter } from "@tanstack/react-router"
import { ArrowRightIcon, ChevronDownIcon } from "lucide-react"

import { StatusIcon } from "@/components/status-label"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu"
import { RelativeTime } from "@/components/relative-time"
import { Skeleton } from "@/components/ui/skeleton"
import { failingQueryCount } from "@/health/health-labels"
import { HealthStatus } from "@/health/health-status"
import { useDashboardHealth } from "@/health/use-dashboard-health"
import {
  useVersionHistory,
  type VersionMeta,
} from "@/history/use-version-history"
import { couldNotLoad } from "@/lib/copy"
import { versionActor } from "@/lib/origin"
import { cn } from "@/lib/utils"

import type { LiveStatus } from "./live/use-dashboard-events"
import { useSetDashboardSearch } from "./search"
import { liveUpdatesText, statusChip, type ChipMark } from "./status-chip-label"
import { versionWhenRoomy, versionWhenTight } from "./top-row-fit"

const listedVersions = 5
const reconnectingText = "Reconnecting to live updates"

type Props = {
  dashboardId: string
  version: number
  latest: number
  current: VersionMeta
  pinned: boolean
  editing: boolean
  status: LiveStatus
  back: string | undefined
}

function listedRows(
  history: ReturnType<typeof useVersionHistory>,
  version: number,
  current: VersionMeta
): VersionMeta[] | undefined {
  const firstPage = history.data?.pages[0]
  if (history.data === undefined || firstPage === undefined) return undefined
  const newest = firstPage.versions.slice(0, listedVersions)
  if (newest.some((item) => item.version === version)) return newest
  const shown =
    history.data.pages
      .flatMap((page) => page.versions)
      .find((item) => item.version === version) ??
    (current.version === version ? current : undefined)
  return shown ? [...newest, shown] : newest
}

function VersionRows({
  rows,
  failed,
  latest,
}: {
  rows: VersionMeta[] | undefined
  failed: boolean
  latest: number
}) {
  if (rows === undefined) {
    if (failed) {
      return (
        <p className="px-2 py-2 text-xs text-muted-foreground">
          {couldNotLoad("versions")}.
        </p>
      )
    }
    return (
      <div className="flex flex-col gap-2 px-2 py-2">
        <Skeleton className="h-9 w-full" />
        <Skeleton className="h-9 w-full" />
      </div>
    )
  }
  return rows.map((item) => (
    <DropdownMenuRadioItem
      key={item.version}
      value={String(item.version)}
      closeOnClick
      className="items-start gap-2.5 px-2 py-2 pr-2 data-checked:bg-muted [&_[data-slot=dropdown-menu-radio-item-indicator]]:hidden"
    >
      <span className="w-6 flex-none text-13 font-semibold">
        v{item.version}
      </span>
      <span className="flex min-w-0 flex-1 flex-col gap-px">
        <span className="text-13">{item.summary || "No summary"}</span>
        <span className="text-xs text-muted-foreground">
          {versionActor(item).who} · <RelativeTime iso={item.created_at} />
        </span>
      </span>
      {item.version === latest ? (
        <span className="text-xs text-muted-foreground">Latest</span>
      ) : null}
    </DropdownMenuRadioItem>
  ))
}

function LiveDot({ status }: { status: LiveStatus }) {
  return (
    <span
      aria-hidden="true"
      className={cn(
        "size-1.5 flex-none rounded-full",
        status === "live"
          ? "bg-status-ok"
          : "bg-status-warning motion-safe:animate-pulse"
      )}
    />
  )
}

function Mark({ mark, status }: { mark: ChipMark; status: LiveStatus }) {
  switch (mark) {
    case "failing":
      return <StatusIcon tone="critical" />
    case "live":
    case "waiting":
      return <LiveDot status={status} />
    case "none":
      return null
  }
}

function useConnectionAnnouncement(status: LiveStatus): string {
  const [seenStatus, setSeenStatus] = useState(status)
  const [announcement, setAnnouncement] = useState("")
  if (status !== seenStatus) {
    setSeenStatus(status)
    if (status === "reconnecting") {
      setAnnouncement(reconnectingText)
    } else if (status === "live" && announcement === reconnectingText) {
      setAnnouncement("Live updates restored")
    }
  }
  return announcement
}

export function StatusChip({
  dashboardId,
  version,
  latest: dashboardLatest,
  current,
  pinned,
  editing,
  status,
  back,
}: Props) {
  const setSearch = useSetDashboardSearch()
  const router = useRouter()
  const history = useVersionHistory(dashboardId)
  const health = useDashboardHealth(dashboardId)
  const button = useRef<HTMLButtonElement>(null)
  const headingId = useId()
  const reasonId = useId()
  const liveId = useId()
  const healthId = useId()
  const latest = Math.max(
    dashboardLatest,
    history.data?.pages[0]?.versions[0]?.version ?? 0
  )
  const chip = statusChip({
    version,
    latest,
    status,
    failing: health.item === null ? 0 : failingQueryCount(health.item),
  })

  const announcement = useConnectionAnnouncement(status)
  const shown = pinned ? version : 0
  const focusAt = useLocation({
    select: (location) => location.state.focusVersionButtonAt,
  })
  useEffect(() => {
    if (focusAt !== shown) return
    button.current?.focus()
    const { publicHref, state: historyState } = router.state.location
    router.history.replace(
      publicHref,
      { ...historyState, focusVersionButtonAt: undefined },
      { ignoreBlocker: true }
    )
  }, [focusAt, shown, router])

  const pick = (next: number) => {
    if (next === shown) return
    setSearch((state) => ({ ...state, version: next || undefined }), {
      state: { focusVersionButtonAt: next },
    })
  }

  return (
    <>
      <DropdownMenu>
        <DropdownMenuTrigger
          render={
            <button
              ref={button}
              type="button"
              aria-label={chip.label}
              title={chip.tooltip ?? undefined}
              data-mark={chip.mark}
              className={cn(
                "ml-0.5 flex h-[26px] shrink-0 items-center gap-1.5 rounded-control border px-2 text-xs font-medium whitespace-nowrap outline-none focus-visible:ring-2 focus-visible:ring-ring",
                chip.older
                  ? "border-status-warning text-status-warning"
                  : "border-transparent text-muted-foreground hover:text-foreground aria-expanded:border-border",
                chip.mark === "failing" && !chip.older && "text-status-critical"
              )}
            />
          }
        >
          <Mark mark={chip.mark} status={status} />
          {chip.text === chip.short ? (
            chip.text
          ) : (
            <>
              <span className={versionWhenRoomy}>{chip.text}</span>
              <span className={versionWhenTight}>{chip.short}</span>
            </>
          )}
          <ChevronDownIcon aria-hidden="true" className="size-3" />
        </DropdownMenuTrigger>
        <DropdownMenuContent
          align="start"
          aria-labelledby={headingId}
          aria-describedby={`${liveId} ${healthId}`}
          className="w-[340px] max-w-[calc(100vw-32px)]"
        >
          <div className="px-2 pt-1.5 pb-1 text-xs text-muted-foreground">
            Status
          </div>
          <p
            id={liveId}
            className="flex items-center gap-2 px-1.5 py-1 text-13"
          >
            <LiveDot status={status} />
            {liveUpdatesText(status)}
          </p>
          <HealthStatus
            dashboardId={dashboardId}
            blockedReason={editing ? "finish the layout first" : null}
            textId={healthId}
          />
          <DropdownMenuSeparator />
          <div className="flex items-center justify-between px-2 pt-1.5 pb-1 text-xs text-muted-foreground">
            <span id={headingId}>Versions</span>
            <span>{latest} saved</span>
          </div>
          {editing ? (
            <p
              id={reasonId}
              className="px-2 pb-1.5 text-xs text-muted-foreground"
            >
              Save or cancel your layout changes to switch versions.
            </p>
          ) : null}
          <DropdownMenuRadioGroup
            value={String(version)}
            disabled={editing}
            aria-describedby={editing ? reasonId : undefined}
            onValueChange={(value) =>
              pick(Number(value) === latest ? 0 : Number(value))
            }
          >
            <VersionRows
              rows={listedRows(history, version, current)}
              failed={history.isError}
              latest={latest}
            />
          </DropdownMenuRadioGroup>
          <DropdownMenuSeparator />
          <DropdownMenuItem
            render={
              <Link
                to="/d/$dashboardId/versions"
                params={{ dashboardId }}
                search={{ back }}
              />
            }
            className="justify-between px-2 py-2"
          >
            Compare versions
            <ArrowRightIcon aria-hidden="true" className="size-3.5" />
          </DropdownMenuItem>
        </DropdownMenuContent>
      </DropdownMenu>
      {chip.older && pinned ? (
        <button
          type="button"
          disabled={editing}
          title={
            editing
              ? "Save or cancel your layout changes to switch versions"
              : undefined
          }
          onClick={() => pick(0)}
          className="shrink-0 rounded-sm text-xs whitespace-nowrap text-on-primary-container outline-none hover:underline focus-visible:ring-2 focus-visible:ring-ring disabled:opacity-50"
        >
          Back to latest
        </button>
      ) : null}
      <span role="status" className="sr-only">
        {announcement}
      </span>
    </>
  )
}
