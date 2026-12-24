import type { ComponentProps, ReactNode } from "react"

import { Button } from "@/components/ui/button"
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from "@/components/ui/tooltip"
import { cn } from "@/lib/utils"

const collapsedLabel = "@max-[1100px]/top:sr-only"
const collapsedBox =
  "@max-[1100px]/top:w-8 @max-[1100px]/top:border-transparent @max-[1100px]/top:bg-transparent @max-[1100px]/top:px-0 @max-[1100px]/top:motion-safe:active:scale-96"

export function ActionButton({
  label,
  icon,
  collapses = false,
  className,
  ...props
}: Omit<ComponentProps<typeof Button>, "children" | "variant"> & {
  label: string
  icon: ReactNode
  collapses?: boolean
}) {
  const button = (
    <Button
      type="button"
      variant="outline"
      className={cn("narrow:h-11", collapses && collapsedBox, className)}
      {...props}
    >
      {icon}
      <span className={collapses ? collapsedLabel : undefined}>{label}</span>
    </Button>
  )
  if (!collapses) return button
  return (
    <Tooltip>
      <TooltipTrigger render={button} />
      <TooltipContent>{label}</TooltipContent>
    </Tooltip>
  )
}
