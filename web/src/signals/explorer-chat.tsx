import { useEffect, useRef, useState } from "react"
import { useQueryClient } from "@tanstack/react-query"
import { Link } from "@tanstack/react-router"
import {
  ArrowLeftIcon,
  ExternalLinkIcon,
  MessageSquareIcon,
} from "lucide-react"

import { chatKeys } from "@/api/keys"
import { ChatMessageRow } from "@/chat/chat-message-row"
import { useChatMessages } from "@/chat/chat-messages"
import { liveRuns } from "@/chat/message-model"
import { useChat } from "@/chat/chats-queries"
import { agentReplyOf, threadsByMessage } from "@/chat/started-threads"
import type { ThreadOpensIn } from "@/chat/message-thread-link"
import { OpenThread } from "@/chat/thread/open-thread"
import { useThreadPlacement } from "@/chat/thread/thread-placement"
import type { ContextChip } from "@/chat/context-chips"
import { Composer } from "@/conversation/composer"
import { ungated } from "@/conversation/delivery"
import { useComposer } from "@/conversation/use-composer"
import type { SentResult } from "@/conversation/use-deliver"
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

function Messages({
  chat,
  message,
  thread,
  opensIn,
}: {
  chat: string
  message: string | undefined
  thread: string | undefined
  opensIn: ThreadOpensIn
}) {
  const { messages } = useChatMessages(chat)
  const end = useRef<HTMLDivElement>(null)
  const count = messages.length
  useEffect(() => {
    end.current?.scrollIntoView({ block: "end" })
  }, [count])
  const live = liveRuns(messages)
  const started = threadsByMessage(messages)
  return (
    <div role="region" aria-label="Conversation" className="flex flex-col">
      {messages.map((entry) => (
        <ChatMessageRow
          key={entry.id}
          chatId={chat}
          message={entry}
          highlighted={entry.id === message && entry.id !== thread}
          threadOpen={entry.id === thread}
          openThreadId={thread}
          opensIn={opensIn}
          liveRunId={live.get(entry.id)}
          startedThreads={started.get(entry.id)}
          {...agentReplyOf(messages, entry)}
        />
      ))}
      <div ref={end} />
    </div>
  )
}

const queryTooLongLabel = "Query too long"

function PanelComposer({
  chat,
  view,
  autoFocus,
  onChat,
}: {
  chat: string | undefined
  view: ExplorerView
  autoFocus: boolean
  onChat: (id: string) => void
}) {
  const queryClient = useQueryClient()
  const viewKey = JSON.stringify([
    view.query,
    view.datasourceUid,
    view.range.from,
    view.range.to,
  ])
  const [dismissed, setDismissed] = useState<string | null>(null)
  const chipShown = dismissed !== viewKey
  const query = explorerQuery(view)
  const chip: ContextChip = {
    id: "results",
    label:
      query.state === "too_long" ? queryTooLongLabel : chipLabel(view.count),
    covers: { kind: "datasource", id: view.datasourceUid },
    ...(query.state === "ready" ? { ref: query.ref } : {}),
    onRemove: () => setDismissed(viewKey),
    removeLabel:
      query.state === "too_long"
        ? "Remove the query status"
        : "Remove these results",
  }
  const model = useComposer({
    subject: null,
    place: { kind: "chat", chatId: chat ?? null },
    gate: ungated,
    contextChips: chipShown ? [chip] : [],
    scope: explorerScope(view),
    range: clampedRange(view.range),
    onSent: (sent: SentResult) => {
      if (sent.via === "chat" && chat === undefined) {
        onChat(sent.request.chat_id ?? sent.request.id)
      }
      if (chat !== undefined) {
        void queryClient.invalidateQueries({
          queryKey: chatKeys.messages(chat),
        })
      }
    },
  })
  return (
    <div className="w-full">
      <Composer
        model={model}
        size="line"
        autoFocus={autoFocus}
        placeholder="Ask about these results"
        contextChips={chipShown ? [chip] : []}
      />
    </div>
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
      footer={
        <PanelComposer
          chat={chat}
          view={view}
          autoFocus={autoFocus}
          onChat={onChat}
        />
      }
    >
      {chat === undefined ? null : (
        <Messages
          chat={chat}
          message={message}
          thread={thread}
          opensIn={opensIn}
        />
      )}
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
