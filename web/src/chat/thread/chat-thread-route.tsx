import { Outlet, useMatch } from "@tanstack/react-router"

import { ChatHeader } from "@/chat/chat-header"
import { useNarrow } from "@/lib/use-narrow"

import { ChatPage } from "../chat-page"
import { useChatName } from "../chats-queries"
import { RunPanel } from "../run-panel/run-panel"
import { ThreadPane } from "./thread-pane"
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
  const narrow = useNarrow()
  const thread = useMatch({ from: threadRouteId, shouldThrow: false })
  const ownsPage =
    thread !== undefined && (narrow || thread.search.view === "page")
  const runShownAsPage = run !== undefined && runPage && !narrow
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
  const narrow = useNarrow()
  const title = useChatName(chatId).title ?? "Chat"
  if (narrow || view === "page") {
    return (
      <ThreadView
        key={threadId}
        chatId={chatId}
        threadId={threadId}
        placement={narrow ? "phone" : "centre"}
        place={{ kind: "chat", chatId, threadId }}
        parentLabel={title}
      />
    )
  }
  if (run !== undefined) return null
  return (
    <ThreadPane
      key={threadId}
      chatId={chatId}
      threadId={threadId}
      chatTitle={title}
    />
  )
}
