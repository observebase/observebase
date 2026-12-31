import type { HTMLAttributes, ReactNode } from "react"

import { cn } from "@/lib/utils"

import { clockTime } from "./message-model"

const ownBubbleClass =
  "relative max-w-message rounded-card bg-muted px-3.5 py-2 text-sm leading-[1.55]"

export function OwnMessage({
  createdAt,
  highlighted = false,
  status,
  after,
  children,
  className,
  ...rest
}: {
  createdAt: string
  highlighted?: boolean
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
      <div className={cn(ownBubbleClass, highlighted && "point-out")}>
        {children}
      </div>
      {status}
      {after === undefined ? null : (
        <div className="flex w-full flex-col items-end">{after}</div>
      )}
    </article>
  )
}
