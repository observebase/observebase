import { useState } from "react"

import {
  Popover,
  PopoverContent,
  PopoverTrigger,
} from "@/components/ui/popover"
import { cn } from "@/lib/utils"

type BylineNameProps = {
  name: string
  acting: string | null
  className?: string | undefined
}

export function BylineName({ name, acting, className }: BylineNameProps) {
  const [open, setOpen] = useState(false)
  if (acting === null) return <span className={className}>{name}</span>
  return (
    <Popover
      open={open}
      onOpenChange={(next, details) => {
        if (!next && details.reason === "trigger-press") return
        setOpen(next)
      }}
    >
      <PopoverTrigger
        openOnHover
        delay={150}
        onFocus={() => setOpen(true)}
        render={
          <button
            type="button"
            className={cn(
              "cursor-default rounded-sm text-left outline-none focus-visible:ring-2 focus-visible:ring-ring",
              className
            )}
          />
        }
      >
        <span>{name}</span>
        <span className="sr-only">, {acting}</span>
      </PopoverTrigger>
      <PopoverContent
        side="top"
        initialFocus={false}
        finalFocus={false}
        aria-hidden="true"
        className="w-auto gap-0 rounded-full px-2 py-0.5 text-11 whitespace-nowrap"
      >
        {acting}
      </PopoverContent>
    </Popover>
  )
}
