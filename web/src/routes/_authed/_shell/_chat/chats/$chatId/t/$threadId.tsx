import { createFileRoute } from "@tanstack/react-router"

import {
  ChatThreadRoute,
  type ThreadViewSearch,
} from "@/chat/thread/chat-thread-route"
import { chatCrumbs, prefetchChat } from "@/signals/chat-signal"

export const Route = createFileRoute(
  "/_authed/_shell/_chat/chats/$chatId/t/$threadId"
)({
  validateSearch: (search: Record<string, unknown>): ThreadViewSearch =>
    search.view === "page" ? { view: "page" } : {},
  staticData: {
    crumbs: chatCrumbs,
    pageTitle: true,
    phoneHeader: true,
  },
  loader: ({ context, params }) =>
    prefetchChat(context.queryClient, params.chatId),
  component: ThreadRoute,
})

function ThreadRoute() {
  const { chatId, threadId } = Route.useParams()
  const { view, run } = Route.useSearch()
  return (
    <ChatThreadRoute
      chatId={chatId}
      threadId={threadId}
      view={view}
      run={run}
    />
  )
}
