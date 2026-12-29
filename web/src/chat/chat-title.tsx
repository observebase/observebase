import type { RefObject } from "react"

import { topRowTitleClass } from "@/shell/top-row-title"

import { ChatRenameForm, ChatRowMenu, chatRowId } from "./chat-row-menu"
import type { Chat } from "./chats-queries"

function rowIdOf(chat: Chat): string {
  return `title-${chat.id}`
}

export function ChatTitle({
  chat,
  title,
  renaming,
  onRenamed,
}: {
  chat: Chat
  title: RefObject<HTMLSpanElement | null>
  renaming: boolean
  onRenamed: () => void
}) {
  if (renaming) {
    return (
      <ChatRenameForm
        request={chat}
        rowId={rowIdOf(chat)}
        onDone={onRenamed}
        className="w-md max-w-full p-0"
      />
    )
  }
  return (
    <span
      ref={title}
      id={chatRowId(rowIdOf(chat))}
      tabIndex={-1}
      aria-current="page"
      className={topRowTitleClass}
    >
      {chat.title}
    </span>
  )
}

export function ChatTitleMenu({
  chat,
  title,
  onRename,
}: {
  chat: Chat
  title: RefObject<HTMLSpanElement | null>
  onRename: () => void
}) {
  const owned =
    chat.visibility === "private" &&
    !chat.read_only &&
    !chat.archived &&
    chat.subject.kind !== "agent"
  if (!owned) return null
  return (
    <ChatRowMenu
      request={chat}
      wholeChat
      current
      onRename={onRename}
      afterDelete={title}
      className="flex-none"
    />
  )
}
