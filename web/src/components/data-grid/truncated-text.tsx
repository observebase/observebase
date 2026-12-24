import type { PointerEvent, ReactNode } from "react"

import { cn } from "@/lib/utils"

export function titleWhenCut(event: PointerEvent<HTMLElement>) {
  const element = event.currentTarget
  const cut =
    element.scrollWidth > element.clientWidth ||
    element.scrollHeight > element.clientHeight
  if (cut) {
    element.title = element.textContent
  } else {
    element.removeAttribute("title")
  }
}

export function TruncatedText({
  children,
  lines,
  className,
}: {
  children: ReactNode
  lines?: 2
  className?: string
}) {
  return (
    <span
      className={cn(
        lines === undefined ? "truncate" : "line-clamp-2 break-words",
        className
      )}
      onPointerEnter={titleWhenCut}
    >
      {children}
    </span>
  )
}
