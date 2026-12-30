import { useState, type ComponentProps } from "react"
import { Link } from "@tanstack/react-router"
import {
  ArrowLeftIcon,
  ExternalLinkIcon,
  MessageSquareIcon,
} from "lucide-react"

import { useChat } from "@/chat/chats-queries"
import type { ContextChip } from "@/chat/context-chips"
import { ConversationComposer, type PageBeside } from "@/chat/conversation"
import { ConversationBody } from "@/chat/conversation-body"
import type { ThreadOpensIn } from "@/chat/message-thread-link"
import { OpenThread } from "@/chat/thread/open-thread"
import { useThreadPlacement } from "@/chat/thread/thread-placement"
import { rightPanelMin } from "@/components/dock/panel-width"
import { Button, buttonVariants } from "@/components/ui/button"
import { chatLink } from "@/lib/links"
import { cn } from "@/lib/utils"
import { SidePanel } from "@/shell/side-panel"
import { TopRowActions } from "@/shell/top-row-actions"
import { TopRowLead } from "@/shell/top-row-lead"

import { chatPanelOpen, chatPanelPatch, type ChatOrigin } from "./chat-origin"
import {
  clampedRange,
  explorerQuery,
  explorerScope,
  type ExplorerView,
} from "./explorer-context"
import { chipLabel } from "./result-model"
import { useSideChatPlace } from "./side-chat-place"

function ExplorerBack({
  chat,
  message,
}: {
  chat: string
  message: string | undefined
}) {
  return (
    <TopRowLead>
      <Link
        {...chatLink(chat)}
        {...(message === undefined ? {} : { search: { message } })}
        aria-label="Back to the chat"
        className={cn(buttonVariants({ size: "icon-sm" }), "mr-2")}
      >
        <ArrowLeftIcon aria-hidden="true" />
      </Link>
    </TopRowLead>
  )
}

function ChatToggle({
  shown,
  onToggle,
}: {
  shown: boolean
  onToggle: () => void
}) {
  return (
    <TopRowActions>
      <Button
        type="button"
        variant="ghost"
        aria-pressed={shown}
        aria-label={shown ? "Chat panel, shown" : "Chat panel, hidden"}
        onClick={onToggle}
      >
        <MessageSquareIcon aria-hidden="true" />
        <span className="@max-[900px]/top:sr-only">Chat</span>
      </Button>
    </TopRowActions>
  )
}

const queryTooLongLabel = "Query too long"

function usePageBeside(view: ExplorerView): PageBeside {
  const viewKey = JSON.stringify([
    view.query,
    view.datasourceUid,
    view.range.from,
    view.range.to,
  ])
  const [dismissed, setDismissed] = useState<string | null>(null)
  const query = explorerQuery(view)
  const chip: ContextChip = {
    id: "results",
    label:
      query.state === "too_long" ? queryTooLongLabel : chipLabel(view.found),
    covers: { kind: "datasource", id: view.datasourceUid },
    ...(query.state === "ready" ? { ref: query.ref } : {}),
    onRemove: () => setDismissed(viewKey),
    removeLabel:
      query.state === "too_long"
        ? "Remove the query status"
        : "Remove these results",
  }
  return {
    chips: dismissed === viewKey ? [] : [chip],
    scope: explorerScope(view),
    range: clampedRange(view.range),
    placeholder: "Ask about these results",
  }
}

const nothingYet = {
  active: false,
  replaying: false,
  afterFinding: false,
  scoped: false,
  queued: false,
}

function OpenChat({
  chatId,
  ...body
}: Omit<ComponentProps<typeof ConversationBody>, "size" | "place">) {
  const place = useSideChatPlace(chatId, body.highlight)
  return (
    <ConversationBody {...body} chatId={chatId} size="panel" place={place} />
  )
}

function ExplorerChatPanel({
  chat,
  message,
  thread,
  opensIn,
  title,
  view,
  autoFocus,
  onClose,
  onChat,
}: {
  chat: string | undefined
  message: string | undefined
  thread: string | undefined
  opensIn: ThreadOpensIn
  title: string
  view: ExplorerView
  autoFocus: boolean
  onClose: () => void
  onChat: (id: string) => void
}) {
  const beside = usePageBeside(view)
  return (
    <SidePanel
      title={title}
      panelKey="explorer-chat"
      kind="explorer-chat"
      takesFocus={false}
      isConversation
      onClose={onClose}
      controls={
        chat === undefined ? undefined : (
          <Link
            {...chatLink(chat)}
            aria-label="Open the chat as a page"
            title="Open the chat as a page"
            className={cn(buttonVariants({ size: "icon-sm" }))}
          >
            <ExternalLinkIcon aria-hidden="true" />
          </Link>
        )
      }
    >
      <div className="flex min-h-0 flex-1 flex-col justify-end">
        {chat === undefined ? (
          <div className="pt-2 pb-1">
            <ConversationComposer
              chatId={null}
              subject={null}
              dashboardTitle={undefined}
              panel={null}
              beside={beside}
              state={nothingYet}
              size="line"
              autoFocus={autoFocus}
              onSent={(request) => onChat(request.chat_id ?? request.id)}
            />
          </div>
        ) : (
          <OpenChat
            key={chat}
            chatId={chat}
            beside={beside}
            highlight={message}
            openThreadId={thread}
            opensIn={opensIn}
            justStarted={autoFocus}
          />
        )}
      </div>
    </SidePanel>
  )
}

const besideChat = { otherPanels: [rightPanelMin] }

export function ExplorerChat({
  search,
  update,
  view,
}: {
  search: ChatOrigin
  update: (patch: ChatOrigin) => void
  view: ExplorerView
}) {
  const open = chatPanelOpen(search)
  const title = useChat(search.chat).data?.chat.title ?? "Chat"
  const placement = useThreadPlacement(besideChat)
  const beside = placement.at === "beside"
  const thread = open && beside ? search.thread : undefined
  const [openedHere, setOpenedHere] = useState(false)
  const setOpen = (next: boolean) => {
    setOpenedHere(next)
    update(chatPanelPatch(search, next))
  }
  return (
    <>
      {search.chat === undefined ? null : (
        <ExplorerBack chat={search.chat} message={search.message} />
      )}
      <ChatToggle shown={open} onToggle={() => setOpen(!open)} />
      {open ? (
        <ExplorerChatPanel
          chat={search.chat}
          message={search.message}
          thread={thread}
          opensIn={beside ? { kind: "explorer" } : { kind: "chat" }}
          title={title}
          view={view}
          autoFocus={openedHere}
          onClose={() => setOpen(false)}
          onChat={(chat) =>
            update({
              chat,
              message: undefined,
              thread: undefined,
              chat_panel: undefined,
            })
          }
        />
      ) : null}
      {search.chat === undefined || thread === undefined ? null : (
        <OpenThread
          chatId={search.chat}
          threadId={thread}
          place={{ kind: "chat", chatId: search.chat, threadId: thread }}
          placement={placement}
          parentLabel={title}
          onClose={() => update({ thread: undefined })}
        />
      )}
    </>
  )
}
