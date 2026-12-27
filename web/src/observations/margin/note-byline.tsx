import type { ReactNode } from "react"

import { AuthorMark } from "@/components/author-mark"
import { RelativeTime } from "@/components/relative-time"
import { markOf, type Actor } from "@/lib/author"

export function NoteByline({
  actor,
  at,
  children,
}: {
  actor: Actor
  at: string
  children?: ReactNode
}) {
  return (
    <span className="flex min-w-0 items-start gap-2">
      <AuthorMark mark={markOf(actor)} size={24} className="flex-none" />
      <span className="min-w-0 flex-1 text-13">
        <span className="flex items-baseline gap-1.5">
          <span className="min-w-0 truncate font-medium">{actor.label}</span>
          <span className="flex-none text-xs text-muted-foreground">
            <RelativeTime iso={at} />
          </span>
        </span>
        {children}
      </span>
    </span>
  )
}
