import { useEffect, useState, type ReactNode } from "react"

import { cn } from "@/lib/utils"

const foldCloseMs = 100

export const fadingInClass =
  "animate-in fade-in-0 animation-duration-(--duration-fast) ease-out"

export const arrivingClass = `${fadingInClass} motion-safe:slide-in-from-bottom-1`

export function Fold({
  open,
  children,
}: {
  open: boolean
  children: ReactNode
}) {
  const [mounted, setMounted] = useState(open)
  if (open && !mounted) setMounted(true)
  useEffect(() => {
    if (open) return
    const timer = window.setTimeout(() => setMounted(false), foldCloseMs)
    return () => window.clearTimeout(timer)
  }, [open])
  return (
    <div
      inert={!open}
      className={cn(
        "grid ease-out motion-safe:transition-[grid-template-rows,opacity]",
        open
          ? "grid-rows-[1fr] opacity-100 duration-(--duration-panel)"
          : "grid-rows-[0fr] opacity-0 duration-100"
      )}
    >
      <div className="min-h-0 overflow-hidden">{mounted ? children : null}</div>
    </div>
  )
}
