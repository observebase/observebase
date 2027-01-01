import type { ReactNode } from "react"

import { formatDateTime } from "@/lib/time"
import { cn } from "@/lib/utils"

import { messageTime } from "./message-model"

type Place = "byline" | "bubble" | "answer" | "bare-answer"

const placeClass: Record<Place, string> = {
  byline: "-top-2.5 right-0",
  bubble: "-top-6.5 right-0",
  answer: "inset-x-3 top-0 max-w-message",
  "bare-answer": "inset-x-3 -top-2.5 max-w-message",
}

export function answerPlace(group: boolean): Place {
  return group ? "answer" : "bare-answer"
}

const shownClass = "pointer-events-auto opacity-100"

const barClass =
  "pointer-events-none group-data-own/message:static sticky top-0 flex flex-none items-center gap-0.5 rounded-control border bg-popover p-0.5 opacity-0 shadow-sm group-has-focus-visible/message:pointer-events-auto group-has-focus-visible/message:opacity-100 group-hover/message:pointer-events-auto group-hover/message:opacity-100 has-data-popup-open:pointer-events-auto has-data-popup-open:opacity-100 [@media(hover:none)]:pointer-events-auto [@media(hover:none)]:static [@media(hover:none)]:opacity-100 [@media(hover:none)]:border-transparent [@media(hover:none)]:bg-transparent [@media(hover:none)]:px-0 [@media(hover:none)]:shadow-none"

export function MessageToolbar({
  at,
  over = "byline",
  shown = false,
  children,
}: {
  at: string
  over?: Place
  shown?: boolean
  children?: ReactNode
}) {
  return (
    <div
      className={cn(
        "pointer-events-none absolute bottom-0 z-10 flex items-start justify-end [@media(hover:none)]:static [@media(hover:none)]:order-last [@media(hover:none)]:mt-1 [@media(hover:none)]:justify-start",
        placeClass[over]
      )}
    >
      <div
        {...(children === undefined
          ? {}
          : { role: "toolbar", "aria-label": "Message actions" })}
        className={cn(barClass, shown && shownClass)}
      >
        <time
          dateTime={at}
          title={formatDateTime(at)}
          className="px-1.5 text-11 whitespace-nowrap text-muted-foreground tabular-nums"
        >
          {messageTime(at)}
        </time>
        {children}
      </div>
    </div>
  )
}
