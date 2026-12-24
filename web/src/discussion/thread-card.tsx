import type { ReactNode } from "react"
import { ChevronRightIcon } from "lucide-react"

import { AuthorMark } from "@/components/author-mark"
import { markOf, type Actor } from "@/lib/author"
import { cn } from "@/lib/utils"

type ThreadCardProps = {
  threadId: string
  openLabel?: string
  icon: ReactNode
  head: string
  title: string | null
  participants: readonly Actor[]
  footer: string
  onOpen?: (threadId: string) => void
  onHover?: (threadId: string | null) => void
}

const frameClass =
  "flex w-full min-w-0 flex-col gap-1 rounded-card border border-border bg-card px-3 py-2.5 text-left"

const pressClass =
  "outline-none hover:bg-muted focus-visible:ring-2 focus-visible:ring-ring"

export function ThreadCard({
  threadId,
  openLabel,
  icon,
  head,
  title,
  participants,
  footer,
  onOpen,
  onHover,
}: ThreadCardProps) {
  const opens = onOpen !== undefined
  const body = (
    <>
      <span className="flex items-center gap-2 text-xs font-medium text-muted-foreground">
        {icon}
        <span className="min-w-0 flex-1 truncate">{head}</span>
        {opens ? (
          <ChevronRightIcon aria-hidden="true" className="size-3.5 flex-none" />
        ) : null}
      </span>
      {title === null || title === "" ? null : (
        <span className="line-clamp-2 text-sm leading-[1.4] font-medium">
          {title}
        </span>
      )}
      <span className="flex items-center gap-2 text-xs text-muted-foreground">
        {participants.length === 0 ? null : (
          <span aria-hidden="true" className="inline-flex pl-1">
            {participants.map((actor) => (
              <AuthorMark
                key={`${actor.kind}:${actor.id}`}
                mark={markOf(actor)}
                size={20}
                className="-ml-1"
              />
            ))}
          </span>
        )}
        <span>{footer}</span>
        {participants.length === 0 ? null : (
          <span className="sr-only">
            {participants.map((actor) => actor.label).join(", ")}
          </span>
        )}
      </span>
    </>
  )
  if (onOpen === undefined) {
    return <div className={frameClass}>{body}</div>
  }
  return (
    <button
      type="button"
      aria-label={openLabel}
      className={cn(frameClass, pressClass)}
      onClick={() => onOpen(threadId)}
      onPointerEnter={() => onHover?.(threadId)}
      onPointerLeave={() => onHover?.(null)}
      onFocus={() => onHover?.(threadId)}
      onBlur={() => onHover?.(null)}
    >
      {body}
    </button>
  )
}
