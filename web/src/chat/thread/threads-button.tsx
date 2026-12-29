import { MessagesSquareIcon } from "lucide-react"

import { Button } from "@/components/ui/button"
import {
  DropdownMenuItem,
  DropdownMenuShortcut,
} from "@/components/ui/dropdown-menu"
import { cn } from "@/lib/utils"

import { useChat } from "../chats-queries"
import { useThreadsToggle } from "./thread-list-store"

export function ThreadsButton({
  chatId,
  total,
  unresolved,
  className,
  touch = false,
}: {
  chatId: string
  total: number
  unresolved: number
  className?: string
  touch?: boolean
}) {
  const { open, toggle } = useThreadsToggle(chatId)
  if (total === 0) return null
  return (
    <Button
      type="button"
      variant="ghost"
      size={touch ? "icon-touch" : "sm"}
      className={cn("flex-none", className)}
      aria-label={`Threads, ${unresolved} not resolved`}
      aria-expanded={open}
      onClick={toggle}
    >
      <MessagesSquareIcon
        aria-hidden="true"
        className={touch ? "size-5" : undefined}
      />
      {touch ? null : (
        <>
          Threads
          <span className="text-muted-foreground tabular-nums">
            {unresolved}
          </span>
        </>
      )}
    </Button>
  )
}

export function ChatThreadsButton({
  chatId,
  ...rest
}: {
  chatId: string
  className?: string
  touch?: boolean
}) {
  const chat = useChat(chatId).data?.chat
  if (chat === undefined || chat.visibility === "shared") return null
  return (
    <ThreadsButton
      chatId={chatId}
      total={chat.threads.total}
      unresolved={chat.threads.open}
      {...rest}
    />
  )
}

export function ChatThreadsItem({ chatId }: { chatId: string }) {
  const chat = useChat(chatId).data?.chat
  const { open, toggle } = useThreadsToggle(chatId)
  if (chat === undefined || chat.visibility === "shared") return null
  if (chat.threads.total === 0) return null
  return (
    <DropdownMenuItem onClick={toggle}>
      <MessagesSquareIcon aria-hidden="true" />
      {open ? "Hide threads" : "Show threads"}
      <DropdownMenuShortcut>{chat.threads.open}</DropdownMenuShortcut>
    </DropdownMenuItem>
  )
}
