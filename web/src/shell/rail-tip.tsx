import type { ReactElement } from "react"

import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from "@/components/ui/tooltip"

export const railItemClass =
  "relative grid size-9 place-items-center rounded-control border border-transparent text-muted-foreground no-underline outline-none hover:bg-nav-active hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring aria-[current=page]:border-border aria-[current=page]:bg-nav-active aria-[current=page]:text-foreground"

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
