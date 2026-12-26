import type { ReactNode } from "react"
import { useLinkProps } from "@tanstack/react-router"
import { ChevronRightIcon } from "lucide-react"

import { StatusIcon } from "@/components/status-label"
import { cn } from "@/lib/utils"

import { countLabel, type NavItem, type ParentState } from "./nav"
import { navIcons } from "./rail"
import { useSidebarStore } from "./sidebar-store"

const focusRing = "outline-none focus-visible:ring-2 focus-visible:ring-ring"

export type NavChildren = {
  label: string
  count: number
  more: boolean
  problem: string | null
  list: ReactNode
}

function Chevron({ open }: { open: boolean }) {
  return (
    <ChevronRightIcon
      aria-hidden="true"
      className={cn(
        "size-3.5 flex-none motion-safe:transition-transform motion-safe:duration-(--duration-fast)",
        open && "rotate-90"
      )}
    />
  )
}

function ChildrenToggle({
  label,
  count,
  more,
  problem,
  open,
  onToggle,
}: Omit<NavChildren, "list"> & { open: boolean; onToggle: () => void }) {
  const shownCount = countLabel(count, more)
  return (
    <button
      type="button"
      aria-label={
        open ? label : [label, shownCount, problem].filter(Boolean).join(", ")
      }
      aria-expanded={open}
      onClick={onToggle}
      className={cn(
        "absolute inset-y-0 right-0 flex min-w-8 items-center justify-end gap-1.5 rounded-control pr-2.5 text-11 text-muted-foreground tabular-nums hover:text-foreground narrow:min-w-11",
        focusRing
      )}
    >
      {open ? null : (
        <>
          {problem === null ? null : <StatusIcon tone="critical" />}
          {shownCount}
        </>
      )}
      <Chevron open={open} />
    </button>
  )
}

function NavLink({
  item,
  state,
  highlighted,
  className,
  onNavigate,
}: {
  item: NavItem
  state: ParentState
  highlighted: boolean
  className?: string | undefined
  onNavigate?: (() => void) | undefined
}) {
  const Icon = navIcons[item.to]
  const linkProps = useLinkProps({
    to: item.to,
    activeOptions: { exact: true },
  })
  return (
    <a
      {...linkProps}
      onClick={(event) => {
        linkProps.onClick?.(event)
        onNavigate?.()
      }}
      aria-current={state === "current" ? "page" : highlighted || undefined}
      className={cn(
        "relative flex h-8 items-center gap-2.5 rounded-control border border-transparent px-2.5 text-sm text-foreground no-underline hover:bg-nav-active aria-[current=page]:bg-nav-active narrow:h-11",
        highlighted && "bg-nav-active",
        focusRing,
        className
      )}
    >
      <Icon aria-hidden="true" className="size-4 flex-none" strokeWidth={1.8} />
      <span
        className={cn(
          "truncate",
          state === "contains-current" && "font-semibold"
        )}
      >
        {item.label}
      </span>
    </a>
  )
}

export function NavRow({
  item,
  state,
  nested,
  onNavigate,
}: {
  item: NavItem
  state: ParentState
  nested: NavChildren | undefined
  onNavigate?: (() => void) | undefined
}) {
  const closed = useSidebarStore((store) => store.closed.includes(item.to))
  const toggleClosed = useSidebarStore((store) => store.toggleClosed)
  const collapsible = nested !== undefined && nested.count > 0
  return (
    <>
      <div className="relative">
        <NavLink
          item={item}
          state={state}
          highlighted={collapsible && closed && state === "contains-current"}
          className={collapsible ? (closed ? "pr-18" : "pr-9") : undefined}
          onNavigate={onNavigate}
        />
        {collapsible ? (
          <ChildrenToggle
            label={nested.label}
            count={nested.count}
            more={nested.more}
            problem={nested.problem}
            open={!closed}
            onToggle={() => toggleClosed(item.to)}
          />
        ) : null}
      </div>
      {closed ? null : nested?.list}
    </>
  )
}

export function NavHeading({ id, children }: { id: string; children: string }) {
  return (
    <div id={id} className="px-2.5 pt-3 pb-1 text-xs text-muted-foreground">
      {children}
    </div>
  )
}

export function NavHeadingToggle({
  open,
  holdsCurrent,
  onToggle,
  children,
}: {
  open: boolean
  holdsCurrent: boolean
  onToggle: () => void
  children: string
}) {
  return (
    <button
      type="button"
      aria-expanded={open}
      aria-current={(!open && holdsCurrent) || undefined}
      onClick={onToggle}
      className={cn(
        "flex h-8 items-center justify-between gap-2 rounded-control px-2.5 text-left text-xs text-muted-foreground hover:bg-nav-active hover:text-foreground aria-[current=true]:bg-nav-active aria-[current=true]:text-foreground narrow:h-11",
        focusRing
      )}
    >
      {children}
      <Chevron open={open} />
    </button>
  )
}
