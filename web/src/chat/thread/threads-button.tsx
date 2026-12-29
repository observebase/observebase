import { MessagesSquareIcon } from "lucide-react"

import { announcePaneOpening } from "@/components/dock/dock-focus"
import { Button } from "@/components/ui/button"
import { cn } from "@/lib/utils"

import { useChat } from "../chats-queries"
import { useThreadList } from "./thread-list-store"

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
  const closeThread = useThreadList((state) => state.closeThread)
  const open =
    useThreadList((state) => state.chatId === chatId) && closeThread === null
  const setOpenIn = useThreadList((state) => state.setOpenIn)
  if (total === 0) return null
  return (
    <Button
      type="button"
      variant="ghost"
      size={touch ? "icon-touch" : "sm"}
      className={cn("flex-none", className)}
      aria-label={`Threads, ${unresolved} not resolved`}
      aria-expanded={open}
      onClick={() => {
        announcePaneOpening()
        closeThread?.()
        setOpenIn(open ? null : chatId)
      }}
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
