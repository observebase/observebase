import type { ReactNode } from "react"

import { Button } from "@/components/ui/button"
import { cn } from "@/lib/utils"

type FilterToolbarProps = {
  children: ReactNode
  summary?: ReactNode
  onClear?: (() => void) | undefined
  label: string
}

export function FilterToolbar({
  children,
  summary,
  onClear,
  label,
}: FilterToolbarProps) {
  return (
    <div
      role="group"
      aria-label={label}
      className="flex flex-wrap items-center gap-2 pb-3"
    >
      {children}
      <Button
        variant="ghost"
        size="sm"
        onClick={onClear}
        aria-hidden={onClear === undefined || undefined}
        tabIndex={onClear === undefined ? -1 : undefined}
        className={cn(onClear === undefined && "invisible narrow:hidden")}
      >
        Clear filters
      </Button>
      {summary ? (
        <div className="ml-auto text-xs text-muted-foreground tabular-nums">
          {summary}
        </div>
      ) : null}
    </div>
  )
}
