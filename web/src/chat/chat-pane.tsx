import { useId, useRef } from "react"

import { useChatPaneStacked } from "@/activity/activity-store"
import { DockHeader } from "@/components/dock/dock-header"
import { DockPanel } from "@/components/dock/dock-panel"
import { useDockFocus } from "@/components/dock/dock-focus"
import { Skeleton } from "@/components/ui/skeleton"
import { runStateText } from "@/observebase/build-page-model"
import { latestTurn } from "@/observebase/conversation"
import { useObservebaseRequest } from "@/observebase/queries"
import { useRevisions } from "@/revisions/queries"

import { useChat } from "./chats-queries"
import { Conversation } from "./conversation"
import { ConversationBody } from "./conversation-body"
import { threadWorking } from "./thread/thread-model"

export function ChatPane({
  requestId,
  onClose,
  opener,
}: {
  requestId: string
  onClose?: () => void
  opener?: () => HTMLElement | null
}) {
  const stacked = useChatPaneStacked()
  const headingId = useId()
  const heading = useRef<HTMLHeadingElement>(null)
  const pane = useRef<HTMLElement>(null)
  const { close } = useDockFocus({ pane, heading, opener, onClose })
  const request = useObservebaseRequest(requestId).data
  const chatId = threadWorking(request) ? (request?.chat_id ?? null) : null
  const chat = useChat(chatId ?? undefined).data
  const dashboardId = request?.dashboard_id ?? null
  const revisions = useRevisions(dashboardId ?? "", {
    enabled: dashboardId !== null && request?.read_only !== true,
  })
  const latest =
    request === undefined ? undefined : latestTurn(request, revisions.data)
  return (
    <DockPanel
      panelKey="chat"
      isConversation
      ref={pane}
      labelledBy={headingId}
      size={{ kind: "chat", name: "the chat" }}
      stacked={stacked}
    >
      <DockHeader
        headingId={headingId}
        headingRef={heading}
        title="Chat"
        description={latest === undefined ? undefined : runStateText(latest)}
        onClose={onClose === undefined ? undefined : close}
        closeLabel="Close panel"
      />
      <div className="flex min-h-0 flex-1 flex-col px-4 pt-3">
        {chatId === null ? (
          <Conversation key={requestId} requestId={requestId} />
        ) : chat === undefined ? (
          <Skeleton aria-busy="true" className="h-24 rounded-card" />
        ) : (
          <ConversationBody
            key={chatId}
            chatId={chatId}
            size="panel"
            asks={request?.read_only !== true}
          />
        )}
      </div>
    </DockPanel>
  )
}
