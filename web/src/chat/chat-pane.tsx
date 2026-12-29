import { useId, useRef } from "react"
import { Link } from "@tanstack/react-router"

import { RunActionRequests } from "@/action-requests/run-action-requests"
import { useChatPaneStacked } from "@/activity/activity-store"
import { DockHeader } from "@/components/dock/dock-header"
import { DockPanel } from "@/components/dock/dock-panel"
import { useDockFocus } from "@/components/dock/dock-focus"
import { chatLink } from "@/lib/links"
import { runStateText } from "@/observebase/build-page-model"
import { latestTurn } from "@/observebase/conversation"
import type { ObservebaseRequest } from "@/observebase/queries"
import { useRevisions } from "@/revisions/queries"

import { useChatMessages } from "./chat-messages"
import { chatWorks, useChat } from "./chats-queries"
import { ConversationBody } from "./conversation-body"
import { useFollowBuild } from "./use-follow-build"

function useFollowLaterBuilds(chatId: string, shownRunId: string) {
  const chat = useChat(chatId).data?.chat
  const { messages } = useChatMessages(chatId, chatWorks(chat))
  useFollowBuild(messages.filter((message) => message.run?.id !== shownRunId))
}

export function ChatPane({
  request,
  chatId,
  onClose,
  opener,
}: {
  request: ObservebaseRequest
  chatId: string
  onClose?: () => void
  opener?: () => HTMLElement | null
}) {
  const stacked = useChatPaneStacked()
  const headingId = useId()
  const heading = useRef<HTMLHeadingElement>(null)
  const pane = useRef<HTMLElement>(null)
  const { close } = useDockFocus({ pane, heading, opener, onClose })
  useFollowLaterBuilds(chatId, request.id)
  const dashboardId = request.dashboard_id
  const revisions = useRevisions(dashboardId ?? "", {
    enabled: dashboardId !== null && !request.read_only,
  })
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
        description={runStateText(latestTurn(request, revisions.data))}
        controls={
          <Link
            {...chatLink(chatId)}
            className="rounded-sm text-xs text-muted-foreground underline outline-none hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring"
          >
            Open the chat page
          </Link>
        }
        onClose={onClose === undefined ? undefined : close}
        closeLabel="Close panel"
      />
      <div className="flex min-h-0 flex-1 flex-col px-4 pt-3">
        <div className="flex flex-none flex-col gap-3 pb-3 empty:hidden">
          <RunActionRequests runId={request.id} steps={request.steps} />
        </div>
        <ConversationBody
          key={chatId}
          chatId={chatId}
          size="panel"
          asks={!request.read_only}
        />
      </div>
    </DockPanel>
  )
}
