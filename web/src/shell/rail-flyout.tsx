import type { ReactElement, ReactNode } from "react"

import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu"
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from "@/components/ui/tooltip"

export const railItemClass =
  "relative grid size-9 place-items-center rounded-control border border-transparent text-muted-foreground no-underline outline-none hover:bg-nav-active hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring aria-[current=page]:border-border aria-[current=page]:bg-nav-active aria-[current=page]:text-foreground data-[popup-open]:border-border data-[popup-open]:bg-nav-active data-[popup-open]:text-foreground"

export const railFlyoutItemClass =
  "h-8 justify-between px-2 text-foreground no-underline"

export const railFlyoutLabelClass =
  "px-2 pt-2 pb-1 text-xs font-normal text-muted-foreground"

export function RailTip({
  label,
  hint,
  children,
}: {
  label: string
  hint?: string | null
  children: ReactElement
}) {
  return (
    <Tooltip>
      <TooltipTrigger render={children} />
      <TooltipContent
        side="right"
        sideOffset={6}
        role="tooltip"
        className="h-7 px-2 py-0 font-medium"
      >
        {label}
        {hint ? (
          <span className="font-normal text-background/70">{hint}</span>
        ) : null}
      </TooltipContent>
    </Tooltip>
  )
}

export function RailFlyout({
  label,
  menuLabel = label,
  icon,
  active,
  children,
}: {
  label: string
  menuLabel?: string
  icon: ReactNode
  active: boolean
  children: ReactNode
}) {
  return (
    <DropdownMenu modal={false}>
      <RailTip label={label}>
        <DropdownMenuTrigger
          render={
            <button
              type="button"
              aria-label={label}
              aria-current={active ? "page" : undefined}
              className={railItemClass}
            />
          }
        >
          {icon}
        </DropdownMenuTrigger>
      </RailTip>
      <DropdownMenuContent
        side="right"
        align="start"
        alignOffset={-14}
        aria-label={menuLabel}
        className="w-[248px]"
      >
        {children}
      </DropdownMenuContent>
    </DropdownMenu>
  )
}
