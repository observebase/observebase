import { Outlet, useMatch, useNavigate } from "@tanstack/react-router"

import { ChatHeader } from "@/chat/chat-header"
import { chatLink } from "@/lib/links"

import { ChatPage } from "../chat-page"
import { useChatName } from "../chats-queries"
import { RunPanel } from "../run-panel/run-panel"
import { ThreadPane } from "./thread-pane"
import { useThreadPlacement } from "./thread-placement"
import { ThreadView } from "./thread-view"

export type ThreadViewSearch = { view?: "page" }

const threadRouteId = "/_authed/_shell/_chat/chats/$chatId/t/$threadId"

export function ChatLayout({
  chatId,
  message,
  run,
  runPage = false,
}: {
  chatId: string
  message: string | undefined
  run: string | undefined
  runPage?: boolean
}) {
  const { at } = useThreadPlacement()
  const thread = useMatch({ from: threadRouteId, shouldThrow: false })
  const ownsPage =
    thread !== undefined &&
    (at === "phone" ||
      thread.search.view === "page" ||
      (run === undefined && at === "instead"))
  const runShownAsPage = run !== undefined && runPage && at !== "phone"
  return (
    <>
      {ownsPage ? null : (
        <>
          {runShownAsPage ? null : (
            <ChatHeader key={`header-${chatId}`} chatId={chatId} />
          )}
          <div className={runShownAsPage ? "hidden" : "contents"}>
            <ChatPage
              key={chatId}
              chatId={chatId}
              highlight={thread?.params.threadId ?? message}
              openThreadId={thread?.params.threadId}
              run={runShownAsPage ? undefined : run}
            />
          </div>
        </>
      )}
      {runShownAsPage ? (
        <RunPanel key={run} chatId={chatId} runId={run} page />
      ) : (
        <Outlet />
      )}
    </>
  )
}

export function ChatThreadRoute({
  chatId,
  threadId,
  view,
  run,
}: {
  chatId: string
  threadId: string
  view: ThreadViewSearch["view"]
  run: string | undefined
}) {
  const { at, foldsSidebar } = useThreadPlacement()
  const navigate = useNavigate()
  const title = useChatName(chatId).title ?? "Chat"
  if (
    at === "phone" ||
    view === "page" ||
    (run === undefined && at === "instead")
  ) {
    return (
      <ThreadView
        key={threadId}
        chatId={chatId}
        threadId={threadId}
        placement={at === "phone" ? "phone" : "centre"}
        place={{ kind: "chat", chatId, threadId }}
        parentLabel={title}
      />
    )
  }
  if (run !== undefined) return null
  return (
    <ThreadPane
      chatId={chatId}
      threadId={threadId}
      place={{ kind: "chat", chatId, threadId }}
      parentLabel={title}
      foldsSidebar={foldsSidebar}
      onClose={() => void navigate(chatLink(chatId))}
    />
  )
}
