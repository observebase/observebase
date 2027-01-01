import { useRef, useState } from "react"
import { Link } from "@tanstack/react-router"
import { ChevronLeftIcon, HistoryIcon, LockIcon } from "lucide-react"

import { Badge } from "@/components/ui/badge"
import { Button, buttonVariants } from "@/components/ui/button"
import { ChatTitle, ChatTitleMenu } from "./chat-title"
import { useChat, useChatName, type Chat } from "./chats-queries"
import { DashboardOfChat, dashboardOf } from "./dashboard-of-chat"
import { useHistoryPanel } from "./history-store"
import { ChatThreadsButton } from "./thread/threads-button"
import { useNarrow } from "@/lib/use-narrow"
import { cn } from "@/lib/utils"
import { PhoneHeader } from "@/shell/phone-header"
import { TopRowActions } from "@/shell/top-row-actions"
import { TopRowTitle, topRowTitleClass } from "@/shell/top-row-title"

type Visibility = { text: string; title: string }

const privateChat: Visibility = {
  text: "Private",
  title: "Only you and Superusers",
}

function ChatTopBar({
  chat,
  chatId,
  title,
  visibility,
}: {
  chat?: Chat | undefined
  chatId?: string
  title: string
  visibility: Visibility | null
}) {
  const narrow = useNarrow()
  const dashboard = chat === undefined ? null : dashboardOf(chat)
  const titleRef = useRef<HTMLSpanElement>(null)
  const [renaming, setRenaming] = useState(false)
  const historyOpen = useHistoryPanel((state) => state.open)
  const setHistoryOpen = useHistoryPanel((state) => state.setOpen)
  return (
    <>
      <TopRowTitle>
        {chat === undefined ? (
          <span aria-current="page" className={topRowTitleClass}>
            {title}
          </span>
        ) : (
          <ChatTitle
            chat={chat}
            title={titleRef}
            renaming={renaming}
            onRenamed={() => setRenaming(false)}
          />
        )}
      </TopRowTitle>
      {narrow || chatId === undefined ? null : (
        <TopRowActions>
          <ChatThreadsButton
            chatId={chatId}
            className="-order-1 h-[30px] gap-1.5 text-13"
          />
        </TopRowActions>
      )}
      {narrow ? null : (
        <TopRowActions>
          <div className="order-last flex items-center gap-1.5 empty:hidden">
            {dashboard === null ? null : (
              <DashboardOfChat
                dashboard={dashboard}
                className="mr-1.5 max-w-[240px] text-13"
              />
            )}
            {visibility === null ? null : (
              <Badge title={visibility.title}>
                <LockIcon aria-hidden="true" />
                {visibility.text}
              </Badge>
            )}
            {chat === undefined ? null : (
              <ChatTitleMenu
                chat={chat}
                title={titleRef}
                onRename={() => setRenaming(true)}
              />
            )}
          </div>
        </TopRowActions>
      )}
      <PhoneHeader>
        <header className="sticky top-0 z-10 hidden h-header-phone flex-none items-center gap-0.5 bg-background px-1 narrow:flex">
          <Link
            to="/chats"
            aria-label="Back to chats"
            className={cn(buttonVariants({ size: "icon-touch" }))}
          >
            <ChevronLeftIcon aria-hidden="true" className="size-5" />
          </Link>
          <div className="flex min-w-0 flex-1 flex-col px-1">
            <span className="truncate text-base leading-5 font-semibold">
              {title}
            </span>
            <span className="flex items-center gap-2 text-xs text-muted-foreground empty:hidden">
              {visibility?.text}
              {dashboard === null ? null : (
                <DashboardOfChat dashboard={dashboard} />
              )}
            </span>
          </div>
          {chatId === undefined || !narrow ? null : (
            <ChatThreadsButton chatId={chatId} touch />
          )}
          <Button
            variant="ghost"
            size="icon-touch"
            aria-label="History"
            aria-expanded={historyOpen}
            onClick={() => setHistoryOpen(!historyOpen)}
          >
            <HistoryIcon aria-hidden="true" className="size-5" />
          </Button>
        </header>
      </PhoneHeader>
    </>
  )
}

export function NewChatHeader() {
  return <ChatTopBar title="New chat" visibility={privateChat} />
}

export function ChatHeader({ chatId }: { chatId: string }) {
  const query = useChat(chatId)
  const name = useChatName(chatId)
  const chat = query.data?.chat
  if (query.isError && chat === undefined) {
    return (
      <ChatTopBar
        title={name.title ?? (name.missing ? "Chat not found" : "Chat")}
        visibility={null}
      />
    )
  }
  const visibility =
    chat === undefined
      ? privateChat
      : chat.visibility === "shared"
        ? null
        : chat.read_only
          ? {
              text: `Only ${chat.owner.name}`,
              title: `Only ${chat.owner.name} and Superusers`,
            }
          : privateChat
  return (
    <ChatTopBar
      chat={chat}
      chatId={chatId}
      title={chat?.title ?? "Chat"}
      visibility={visibility}
    />
  )
}
