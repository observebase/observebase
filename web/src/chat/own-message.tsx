import type { HTMLAttributes, ReactNode } from "react"

import { cn } from "@/lib/utils"

import { messageActionsClass } from "./message-action-class"
import { clockTime } from "./message-model"

const ownBubbleClass =
  "max-w-message rounded-card bg-muted px-3.5 py-2 text-sm leading-[1.55]"

export function OwnMessage({
  createdAt,
  highlighted = false,
  actions,
  actionsShown = false,
  status,
  after,
  children,
  className,
  ...rest
}: {
  createdAt: string
  highlighted?: boolean
  actions?: ReactNode
  actionsShown?: boolean
  status?: ReactNode
  after?: ReactNode
  children: ReactNode
} & HTMLAttributes<HTMLElement>) {
  return (
    <article
      aria-label={`You, ${clockTime(createdAt)}`}
      data-own=""
      {...rest}
      className={cn(
        "group/message relative flex scroll-mt-4 flex-col items-end pt-5 pl-24 narrow:pl-10",
        className
      )}
    >
      <div
        className={cn(
          ownBubbleClass,
          "max-w-message",
          highlighted && "point-out"
        )}
      >
        {children}
      </div>
      <div className="mt-0.5 flex min-h-7 items-center gap-1.5">
        <div className={cn(messageActionsClass, actionsShown && "opacity-100")}>
          <time
            dateTime={createdAt}
            className="px-1.5 text-11 text-muted-foreground"
          >
            {clockTime(createdAt)}
          </time>
          {actions}
        </div>
        {status}
      </div>
      {after === undefined ? null : (
        <div className="flex w-full flex-col items-end">{after}</div>
      )}
    </article>
  )
}
