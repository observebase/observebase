import type { ReactNode } from "react"

import { OwnMessage } from "@/chat/own-message"
import { cn } from "@/lib/utils"

import {
  EntryItem,
  EntrySubject,
  UnreadMark,
  type EntryProps,
} from "./entry-frame"

export function OwnEntry({
  at,
  verb,
  panel,
  edited = false,
  focused,
  unread,
  shownThreadId,
  className,
  status,
  after,
  below,
  children,
}: Omit<EntryProps, "avatar" | "who" | "acting" | "nested"> & {
  status?: ReactNode
  after?: ReactNode
  below?: ReactNode
}) {
  return (
    <EntryItem
      focused={focused}
      unread={unread}
      shownThreadId={shownThreadId}
      className={cn("flex-col gap-1", className)}
    >
      <OwnMessage
        createdAt={at}
        after={after}
        status={
          <span className="mt-1 flex flex-wrap items-center justify-end gap-x-1.5 gap-y-1 text-xs text-muted-foreground empty:hidden">
            {unread === undefined ? null : <UnreadMark {...unread} />}
            <EntrySubject verb={verb} panel={panel} />
            {status}
            {edited ? <span>edited</span> : null}
          </span>
        }
      >
        {children}
      </OwnMessage>
      {below}
    </EntryItem>
  )
}
