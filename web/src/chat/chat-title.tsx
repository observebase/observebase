import { useRef, useState } from "react"

import { topRowTitleClass } from "@/shell/top-row-title"

import { ChatRenameForm, ChatRowMenu, chatRowId } from "./chat-row-menu"
import type { Chat } from "./chats-queries"

export function ChatTitle({ chat }: { chat: Chat }) {
  const title = useRef<HTMLSpanElement>(null)
  const [renaming, setRenaming] = useState(false)
  const rowId = `title-${chat.id}`
  const owned =
    chat.visibility === "private" &&
    !chat.read_only &&
    !chat.archived &&
    chat.subject.kind !== "agent"
  if (renaming) {
    return (
      <ChatRenameForm
        request={chat}
        rowId={rowId}
        onDone={() => setRenaming(false)}
        className="w-md max-w-full p-0"
      />
    )
  }
  return (
    <>
      <span
        ref={title}
        id={chatRowId(rowId)}
        tabIndex={-1}
        aria-current="page"
        className={topRowTitleClass}
      >
        {chat.title}
      </span>
      {owned ? (
        <ChatRowMenu
          request={chat}
          wholeChat
          current
          onRename={() => setRenaming(true)}
          afterDelete={title}
          className="flex-none"
        />
      ) : null}
    </>
  )
}
