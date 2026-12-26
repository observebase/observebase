import {
  Fragment,
  useEffect,
  useId,
  useRef,
  useState,
  type PointerEvent,
  type ReactNode,
} from "react"
import { useLinkProps, useRouteContext } from "@tanstack/react-router"
import { PanelLeftCloseIcon } from "lucide-react"

import { useServerOffers } from "@/api/me"
import { Wordmark } from "@/components/brand/wordmark"
import { useNavPathname } from "@/signals/chat-signal"
import {
  exploreText,
  sourceRows,
  type ExploreKind,
} from "@/datasources/sources"
import { useListedSources } from "@/datasources/use-sources"
import { edition } from "@/edition"
import { modChordLabel } from "@/lib/shortcuts"
import { cn } from "@/lib/utils"
import {
  PinnedDashboards,
  pinRows,
  usePinProblems,
  useVisiblePins,
} from "@/pins/pinned-dashboards"

import { AccountMenu } from "./account-menu"
import { AuditList, auditRows } from "./audit-list"
import {
  isNavItemActive,
  mainGroups,
  subNavState,
  visibleNavItems,
  type NavItem,
  type NavPath,
  type SubNavRow,
} from "./nav"
import {
  OpenObservations,
  observationRows,
  useOpenObservationsPage,
} from "./open-observations"
import {
  NavHeading,
  NavHeadingToggle,
  NavRow,
  type NavChildren,
} from "./nav-row"
import { RailContent } from "./rail"
import { ScrollWithMoreCue } from "./scroll-with-more-cue"
import { sidebarChordKey, sidebarKeyShortcuts } from "./sidebar-shortcut"
import { useSidebarStore } from "./sidebar-store"
import { SourceList } from "./source-list"
import {
  clampSidebarWidth,
  keyboardWidth,
  sidebarCollapsedWidth,
  sidebarMaxWidth,
  sidebarMinWidth,
} from "./sidebar-width"
import { useFoldedByWidth } from "./use-folded"

type SubList = Omit<NavChildren, "count" | "list"> & {
  rows: readonly SubNavRow[]
  render: (currentId: string | null) => ReactNode
}

const focusRing = "outline-none focus-visible:ring-2 focus-visible:ring-ring"

function HomeLink({ onNavigate }: { onNavigate?: (() => void) | undefined }) {
  const linkProps = useLinkProps({ to: "/" })
  return (
    <a
      {...linkProps}
      onClick={(event) => {
        linkProps.onClick?.(event)
        onNavigate?.()
      }}
      aria-label="Observebase home"
      aria-current={undefined}
      className={cn(
        "flex min-h-[34px] items-center rounded-control px-2.5 no-underline",
        focusRing
      )}
    >
      <Wordmark size={17} />
    </a>
  )
}

function ResizeGrip({
  shown,
  onDrag,
}: {
  shown: number
  onDrag: (width: number | null) => void
}) {
  const width = useSidebarStore((state) => state.width)
  const setWidth = useSidebarStore((state) => state.setWidth)
  const resetWidth = useSidebarStore((state) => state.resetWidth)
  const drag = useRef<{
    pointerId: number
    startX: number
    startWidth: number
    latest: number
  } | null>(null)

  function onPointerDown(event: PointerEvent<HTMLDivElement>) {
    if (event.button !== 0) return
    event.preventDefault()
    event.currentTarget.setPointerCapture(event.pointerId)
    drag.current = {
      pointerId: event.pointerId,
      startX: event.clientX,
      startWidth: width,
      latest: width,
    }
    document.body.style.cursor = "col-resize"
    document.body.style.userSelect = "none"
  }

  function onPointerMove(event: PointerEvent<HTMLDivElement>) {
    const current = drag.current
    if (!current) return
    current.latest = clampSidebarWidth(
      current.startWidth + event.clientX - current.startX
    )
    onDrag(current.latest)
  }

  function endDrag(event?: PointerEvent<HTMLDivElement>) {
    const current = drag.current
    if (!current) return
    drag.current = null
    setWidth(current.latest)
    onDrag(null)
    const target = event?.currentTarget
    if (target?.hasPointerCapture(current.pointerId)) {
      target.releasePointerCapture(current.pointerId)
    }
    document.body.style.cursor = ""
    document.body.style.userSelect = ""
  }

  useEffect(
    () => () => {
      if (!drag.current) return
      drag.current = null
      document.body.style.cursor = ""
      document.body.style.userSelect = ""
      onDrag(null)
    },
    [onDrag]
  )

  return (
    <div
      role="separator"
      aria-orientation="vertical"
      aria-label="Resize sidebar"
      aria-controls="app-sidebar"
      aria-valuenow={shown}
      aria-valuemin={sidebarMinWidth}
      aria-valuemax={sidebarMaxWidth}
      aria-valuetext={`${shown} pixels`}
      tabIndex={0}
      title="Drag to resize, double-click to reset"
      onPointerDown={onPointerDown}
      onPointerMove={onPointerMove}
      onPointerUp={endDrag}
      onPointerCancel={endDrag}
      onLostPointerCapture={endDrag}
      onDoubleClick={resetWidth}
      onKeyDown={(event) => {
        const next = keyboardWidth(width, event.key, event.shiftKey)
        if (next === null) return
        event.preventDefault()
        setWidth(next)
      }}
      className={cn(
        "group absolute top-0 -right-1 bottom-0 z-10 grid w-2 cursor-col-resize touch-none place-items-center rounded-control",
        focusRing
      )}
    >
      <span className="h-9 w-1 rounded-[2px] bg-border group-hover:bg-muted-foreground/50" />
    </div>
  )
}

function CollapseButton() {
  const setCollapsed = useSidebarStore((state) => state.setCollapsed)
  return (
    <button
      type="button"
      aria-label="Collapse sidebar"
      title={`Collapse sidebar  ${modChordLabel(navigator.userAgent, sidebarChordKey)}`}
      aria-keyshortcuts={sidebarKeyShortcuts}
      aria-expanded={true}
      aria-controls="app-sidebar"
      onClick={() => setCollapsed(true)}
      className="grid size-8 flex-none place-items-center rounded-control text-muted-foreground outline-none hover:bg-muted hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring"
    >
      <PanelLeftCloseIcon
        aria-hidden="true"
        className="size-4"
        strokeWidth={1.8}
      />
    </button>
  )
}

export function SidebarContent({
  onNavigate,
  footerAction,
}: {
  onNavigate?: () => void
  footerAction?: ReactNode
}) {
  const pathname = useNavPathname()
  const headingId = useId()
  const { principal } = useRouteContext({ from: "/_authed" })
  const offers = useServerOffers()
  const items = visibleNavItems(principal.role, offers)
  const manage = items.filter((item) => item.group === "manage")
  const manageOpen = useSidebarStore(
    (state) => !state.closed.includes("manage")
  )
  const toggleClosed = useSidebarStore((state) => state.toggleClosed)

  const openObservations = useOpenObservationsPage()
  const pinned = useVisiblePins()
  const pinProblems = usePinProblems(pinned.pins)
  const sources = {
    logs: useListedSources("logs"),
    traces: useListedSources("traces"),
    metrics: useListedSources("metrics"),
  }

  function sourceList(kind: ExploreKind): SubList {
    const listed = sources[kind]
    const down = listed.shown.filter((source) => !source.healthy).length
    return {
      label: exploreText[kind].sources,
      rows: sourceRows(kind, listed.shown),
      more: listed.more,
      problem: down === 0 ? null : `${down} unavailable`,
      render: (currentId) => (
        <SourceList
          kind={kind}
          {...listed}
          currentId={currentId}
          onNavigate={onNavigate}
        />
      ),
    }
  }

  const subLists: Partial<Record<NavPath, SubList>> = {
    "/observations": {
      label: "Open observations",
      rows: observationRows(openObservations.observations),
      more: openObservations.more,
      problem: null,
      render: (currentId) => (
        <OpenObservations
          {...openObservations}
          currentId={currentId}
          onNavigate={onNavigate}
        />
      ),
    },
    "/dashboards": {
      label: "Pinned dashboards",
      rows: pinRows(pinned.pins),
      more: pinned.more && !pinned.expanded,
      problem: pinProblems === 0 ? null : `${pinProblems} with problems`,
      render: (currentId) => (
        <PinnedDashboards
          {...pinned}
          currentId={currentId}
          onNavigate={onNavigate}
        />
      ),
    },
    "/logs": sourceList("logs"),
    "/traces": sourceList("traces"),
    "/explore/metrics": sourceList("metrics"),
    "/audit": {
      label: "Audit pages",
      rows: auditRows,
      more: false,
      problem: null,
      render: (currentId) => (
        <AuditList currentId={currentId} onNavigate={onNavigate} />
      ),
    },
  }

  function renderItems(list: readonly NavItem[]) {
    return list.map((item) => {
      const subList = subLists[item.to]
      const { parent, currentId } = subNavState(
        item,
        subList?.rows ?? [],
        pathname
      )
      const shown =
        subList === undefined || (item.to === "/audit" && currentId === null)
          ? undefined
          : {
              label: subList.label,
              count: subList.rows.length,
              more: subList.more,
              problem: subList.problem,
              list: subList.render(currentId),
            }
      return (
        <NavRow
          key={item.to}
          item={item}
          state={parent}
          nested={shown}
          onNavigate={onNavigate}
        />
      )
    })
  }

  return (
    <>
      <div className="mb-2.5 flex items-center">
        <HomeLink onNavigate={onNavigate} />
      </div>
      {edition.SidebarWorkspace ? (
        <div className="mb-2 empty:hidden">
          <edition.SidebarWorkspace />
        </div>
      ) : null}
      <ScrollWithMoreCue className="-m-[3px] flex min-h-0 flex-1 flex-col gap-0.5 p-[3px]">
        {mainGroups.map(({ id, label }) => {
          const shown = items.filter((item) => item.group === id)
          if (shown.length === 0) return null
          if (label === null) {
            return <Fragment key={id}>{renderItems(shown)}</Fragment>
          }
          return (
            <div
              key={id}
              role="group"
              aria-labelledby={`${headingId}-${id}`}
              className="flex flex-col gap-0.5"
            >
              <NavHeading id={`${headingId}-${id}`}>{label}</NavHeading>
              {renderItems(shown)}
            </div>
          )
        })}
      </ScrollWithMoreCue>
      <ScrollWithMoreCue
        role="group"
        aria-label="Manage"
        className="-m-[3px] flex min-h-0 shrink flex-col gap-0.5 p-[3px] pb-[7px]"
      >
        <NavHeadingToggle
          open={manageOpen}
          holdsCurrent={manage.some(({ to }) => isNavItemActive(to, pathname))}
          onToggle={() => toggleClosed("manage")}
        >
          Manage
        </NavHeadingToggle>
        {manageOpen ? renderItems(manage) : null}
      </ScrollWithMoreCue>
      <div className="flex items-center gap-1">
        <AccountMenu collapsed={false} />
        {footerAction}
      </div>
    </>
  )
}

export function Sidebar({ rail = false }: { rail?: boolean }) {
  const width = useSidebarStore((state) => state.width)
  const storedCollapsed = useSidebarStore((state) => state.collapsed)
  const folded = useFoldedByWidth()
  const forced = rail || folded
  const collapsed = forced || storedCollapsed
  const [dragWidth, setDragWidth] = useState<number | null>(null)
  const shown = collapsed ? sidebarCollapsedWidth : (dragWidth ?? width)

  return (
    <nav
      id="app-sidebar"
      aria-label="Main"
      className={cn(
        "relative flex flex-none flex-col narrow:hidden",
        collapsed ? "items-center gap-1 px-2 py-3" : "gap-0.5 pt-3.5 pb-3",
        rail && "sticky top-0 h-svh self-start bg-chrome"
      )}
      style={collapsed ? { width: shown } : { width: shown, paddingInline: 10 }}
    >
      {collapsed ? (
        <RailContent forced={forced} />
      ) : (
        <>
          <SidebarContent footerAction={<CollapseButton />} />
          <ResizeGrip shown={shown} onDrag={setDragWidth} />
        </>
      )}
    </nav>
  )
}
