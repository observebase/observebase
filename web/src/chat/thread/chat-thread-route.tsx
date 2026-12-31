import { useLayoutEffect, useRef } from "react"
import { Navigate, Outlet, useMatch, useNavigate } from "@tanstack/react-router"

import { ChatHeader } from "@/chat/chat-header"
import { useFeedKeeper, type FeedKeeper } from "@/lib/feed-place"
import {
  chatLink,
  dashboardLink,
  observationLink,
  proposalLink,
} from "@/lib/links"

import { ChatPage } from "../chat-page"
import {
  useChatName,
  useSharedChatSubject,
  type ChatSubject,
} from "../chats-queries"
import {
  bringTraceForward,
  useIsThreadOpenedLast,
} from "../run-panel/trace-holder"
import { RunPanel } from "../run-panel/run-panel"
import { OpenThread } from "./open-thread"
import { OpenThreadList } from "./open-thread-list"
import { useThreadListEndsWith, useThreadListOf } from "./thread-list-store"
import { useThreadPlacement, type ThreadPlacement } from "./thread-placement"

export type ThreadViewSearch = { view?: "page" }

const threadRouteId = "/_authed/_shell/_chat/chats/$chatId/t/$threadId"

function threadOwnsPage(
  at: ThreadPlacement["at"],
  view: ThreadViewSearch["view"],
  runForward: boolean
): boolean {
  return at === "phone" || view === "page" || (at === "instead" && !runForward)
}

function ChatBehind({
  chatId,
  covered,
  run,
  ...page
}: {
  chatId: string
  covered: boolean
  highlight: string | undefined
  openThreadId: string | undefined
  place: FeedKeeper
  run: string | undefined
}) {
  return (
    <>
      {covered ? null : <ChatHeader key={`header-${chatId}`} chatId={chatId} />}
      <div className={covered ? "hidden" : "contents"}>
        <ChatPage
          key={chatId}
          chatId={chatId}
          run={covered ? undefined : run}
          {...page}
        />
      </div>
    </>
  )
}

type ChatLayoutProps = {
  chatId: string
  message: string | undefined
  run: string | undefined
  runPage?: boolean
}

export function ChatLayout(props: ChatLayoutProps) {
  const { chatId, message, run } = props
  const thread = useMatch({ from: threadRouteId, shouldThrow: false })
  const subject = useSharedChatSubject(chatId)
  const asksForPage = run !== undefined || thread?.search.view === "page"
  const discussion =
    subject === undefined || asksForPage
      ? null
      : discussionPlace(subject, thread?.params.threadId ?? message)
  return discussion ?? <OpenChatLayout {...props} />
}

function discussionPlace(
  { kind, id }: ChatSubject,
  threadId: string | undefined
) {
  const thread = threadId === undefined ? {} : { thread: threadId }
  switch (kind) {
    case "dashboard":
      return (
        <Navigate
          {...dashboardLink(id)}
          search={{ tab: "discussion", ...thread }}
          replace
        />
      )
    case "observation":
      return <Navigate {...observationLink(id)} search={thread} replace />
    case "proposal":
      return <Navigate {...proposalLink(id)} search={thread} replace />
    case "custom_agent":
      return null
  }
}

function OpenChatLayout({
  chatId,
  message,
  run,
  runPage = false,
}: ChatLayoutProps) {
  const { at, foldsSidebar } = useThreadPlacement()
  const thread = useMatch({ from: threadRouteId, shouldThrow: false })
  const threadId = thread?.params.threadId
  const runForward = !useIsThreadOpenedLast() && run !== undefined
  const place = useFeedKeeper(chatId)
  useThreadListEndsWith(chatId)
  const parentLabel = useChatName(chatId).title ?? "Chat"
  const listShown =
    useThreadListOf(chatId) && thread === undefined && run === undefined
  useLayoutEffect(() => {
    if (run !== undefined) bringTraceForward()
  }, [run])
  const lastThread = useRef<string | undefined>(undefined)
  useLayoutEffect(() => {
    if (threadId !== undefined) lastThread.current = threadId
    else if (message !== undefined && message !== lastThread.current) {
      place.forget()
    }
  }, [threadId, message, place])
  const ownsPage =
    (listShown && at !== "beside") ||
    (thread !== undefined && threadOwnsPage(at, thread.search.view, runForward))
  const runShownAsPage = run !== undefined && runPage && at !== "phone"
  return (
    <>
      {ownsPage ? null : (
        <ChatBehind
          chatId={chatId}
          covered={runShownAsPage}
          highlight={threadId ?? message}
          openThreadId={threadId}
          place={place}
          run={run}
        />
      )}
      {runShownAsPage ? (
        <RunPanel key={run} chatId={chatId} runId={run} page />
      ) : (
        <Outlet />
      )}
      {listShown ? (
        <OpenThreadList
          source={{ kind: "chat", chatId, opensIn: { kind: "chat" } }}
          look={
            at === "beside" ? { at: "beside", foldsSidebar } : { at: "page" }
          }
          backLabel={`Back to ${parentLabel}`}
        />
      ) : null}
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
  const placement = useThreadPlacement({ inPlace: view === "page" })
  const runForward = !useIsThreadOpenedLast() && run !== undefined
  const navigate = useNavigate()
  const title = useChatName(chatId).title ?? "Chat"
  if (runForward && view !== "page" && placement.at === "instead") {
    return null
  }
  return (
    <OpenThread
      chatId={chatId}
      threadId={threadId}
      place={{ kind: "chat", chatId, threadId }}
      placement={placement}
      parentLabel={title}
      phoneBar
      onClose={() => void navigate({ ...chatLink(chatId), search: { run } })}
    />
  )
}
