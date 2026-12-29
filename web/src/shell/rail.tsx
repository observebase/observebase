import { useRef, type ReactNode } from "react"
import { Link, useRouteContext } from "@tanstack/react-router"
import { PanelLeftOpenIcon } from "lucide-react"

import { useServerOffers } from "@/api/me"
import { Mark } from "@/components/brand/mark"
import { useNavPathname } from "@/signals/chat-signal"
import { modChordLabel } from "@/lib/shortcuts"

import { AccountMenu } from "./account-menu"
import {
  countLabel,
  isNavItemActive,
  visibleNavItems,
  type NavItem,
  type NavPath,
} from "./nav"
import { navIcons } from "./nav-icons"
import {
  useOpenObservationsPage,
  useUnreadOpenCount,
} from "./open-observations"
import { RailTip, railItemClass } from "./rail-tip"
import { SidebarSheet } from "./sidebar-sheet"
import { sidebarChordKey, sidebarKeyShortcuts } from "./sidebar-shortcut"
import { useSidebarStore } from "./sidebar-store"

type RailBadge = {
  hint: string | null
  ariaLabel: string
  decoration: ReactNode
}

function RailLink({
  item,
  active,
  badge,
}: {
  item: NavItem
  active: boolean
  badge: RailBadge
}) {
  const Icon = navIcons[item.to]
  return (
    <RailTip label={item.label} hint={badge.hint}>
      <Link
        to={item.to}
        aria-label={badge.ariaLabel}
        aria-current={active ? "page" : undefined}
        className={railItemClass}
      >
        <Icon aria-hidden="true" className="size-4" strokeWidth={1.8} />
        {badge.decoration}
      </Link>
    </RailTip>
  )
}

function useRailBadges(): Partial<Record<NavPath, RailBadge>> {
  const open = useOpenObservationsPage()
  const openCount = countLabel(open.observations.length, open.more)
  const unreadOpen = useUnreadOpenCount(open.observations)
  const unreadNote = unreadOpen > 0 ? `, ${unreadOpen} unread` : ""
  if (openCount === null) return {}
  return {
    "/observations": {
      hint: `${openCount} open${unreadNote}`,
      ariaLabel: `Observations, ${openCount} open${unreadNote}`,
      decoration:
        unreadOpen > 0 ? (
          <span
            aria-hidden="true"
            className="absolute top-1.5 right-1.5 size-2 rounded-full border-2 border-chrome bg-primary"
          />
        ) : null,
    },
  }
}

function ExpandButton({ forced }: { forced: boolean }) {
  const setCollapsed = useSidebarStore((state) => state.setCollapsed)
  const sheetOpen = useSidebarStore((state) => state.sheetOpen)
  const setSheetOpen = useSidebarStore((state) => state.setSheetOpen)
  const expandRef = useRef<HTMLButtonElement>(null)
  const expandHint = modChordLabel(navigator.userAgent, sidebarChordKey)
  const icon = (
    <PanelLeftOpenIcon
      aria-hidden="true"
      className="size-4"
      strokeWidth={1.8}
    />
  )

  if (!forced) {
    return (
      <RailTip label="Expand sidebar" hint={expandHint}>
        <button
          type="button"
          aria-label="Expand sidebar"
          aria-keyshortcuts={sidebarKeyShortcuts}
          aria-expanded={false}
          aria-controls="app-sidebar"
          onClick={() => setCollapsed(false)}
          className={railItemClass}
        >
          {icon}
        </button>
      </RailTip>
    )
  }
  return (
    <>
      <RailTip label="Expand sidebar" hint={expandHint}>
        <button
          ref={expandRef}
          type="button"
          aria-label="Expand sidebar"
          aria-keyshortcuts={sidebarKeyShortcuts}
          aria-haspopup="dialog"
          aria-expanded={sheetOpen}
          onClick={() => setSheetOpen(true)}
          className={railItemClass}
        >
          {icon}
        </button>
      </RailTip>
      <SidebarSheet
        open={sheetOpen}
        onOpenChange={setSheetOpen}
        returnFocus={expandRef}
      />
    </>
  )
}

export function RailContent({ forced }: { forced: boolean }) {
  const pathname = useNavPathname()
  const { principal } = useRouteContext({ from: "/_authed" })
  const offers = useServerOffers()
  const items = visibleNavItems(principal.role, offers)
  const main = items.filter((item) => item.group !== "manage")
  const manage = items.filter((item) => item.group === "manage")
  const badges = useRailBadges()

  function renderItems(list: readonly NavItem[]) {
    return list.map((item) => (
      <RailLink
        key={item.to}
        item={item}
        active={isNavItemActive(item.to, pathname)}
        badge={
          badges[item.to] ?? {
            hint: null,
            ariaLabel: item.label,
            decoration: null,
          }
        }
      />
    ))
  }

  return (
    <>
      <RailTip label="Observebase">
        <Link
          to="/"
          aria-label="Observebase home"
          className="grid size-9 place-items-center rounded-control outline-none focus-visible:ring-2 focus-visible:ring-ring"
        >
          <Mark size={22} />
        </Link>
      </RailTip>
      {renderItems(main)}
      <span aria-hidden="true" className="my-2 h-px w-5 bg-border" />
      {renderItems(manage)}
      <div className="flex-1" />
      <ExpandButton forced={forced} />
      <AccountMenu collapsed />
    </>
  )
}
