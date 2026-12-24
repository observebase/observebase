import { createFileRoute } from "@tanstack/react-router"

import { NewChatHeader } from "@/chat/chat-header"
import { parseAskSearch, type AskSearch } from "@/chat/ask-search"
import { ChatHome } from "@/chat/chat-home"
import { useDocumentTitle } from "@/lib/document-title"

export const Route = createFileRoute("/_authed/_shell/_chat/ask")({
  validateSearch: (search: Record<string, unknown>): AskSearch =>
    parseAskSearch(search),
  staticData: {
    crumbs: [{ label: "Chats", to: "/chats" }],
    pageTitle: true,
    phoneHeader: true,
  },
  component: Ask,
})

function Ask() {
  useDocumentTitle("Ask - Observebase")
  const { prompt, dashboard, kind } = Route.useSearch()
  return (
    <>
      <NewChatHeader />
      <ChatHome initialPrompt={prompt} dashboardId={dashboard} kind={kind} />
    </>
  )
}
