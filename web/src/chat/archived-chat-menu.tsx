import type { RefObject } from "react"
import { ArchiveRestoreIcon, EllipsisIcon } from "lucide-react"
import { toast } from "sonner"

import { problemText } from "@/api/errors"
import { Button } from "@/components/ui/button"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu"

import { useUnarchiveChat, type Chat } from "./chats-queries"

export function ArchivedChatMenu({
  chat,
  afterUnarchive,
  className,
}: {
  chat: Pick<Chat, "id" | "title">
  afterUnarchive: RefObject<HTMLElement | null>
  className?: string
}) {
  const unarchive = useUnarchiveChat(chat.id)

  function restore() {
    unarchive.mutate(undefined, {
      onSuccess: () => {
        toast.success(`Unarchived ${chat.title}`)
        afterUnarchive.current?.focus({ preventScroll: true })
      },
      onError: (error) =>
        toast.error(
          problemText(error, {
            fallback: "The chat could not be unarchived. Try again.",
          })
        ),
    })
  }

  return (
    <DropdownMenu>
      <DropdownMenuTrigger
        render={
          <Button
            size="icon-sm"
            aria-label={`Chat actions: ${chat.title}`}
            className={className}
          />
        }
      >
        <EllipsisIcon aria-hidden="true" />
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end" className="min-w-max">
        <DropdownMenuItem disabled={unarchive.isPending} onClick={restore}>
          <ArchiveRestoreIcon aria-hidden="true" />
          Unarchive
        </DropdownMenuItem>
      </DropdownMenuContent>
    </DropdownMenu>
  )
}
