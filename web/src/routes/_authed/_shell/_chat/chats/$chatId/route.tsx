import { createFileRoute } from "@tanstack/react-router"

import { ChatLayout } from "@/chat/thread/chat-thread-route"

type ChatSearch = {
  message?: string
  run?: string | undefined
  runView?: "page" | undefined
}

function nonEmpty(value: unknown): string | undefined {
  return typeof value === "string" && value !== "" ? value : undefined
}

export const Route = createFileRoute("/_authed/_shell/_chat/chats/$chatId")({
  validateSearch: (search: Record<string, unknown>): ChatSearch => {
    const message = nonEmpty(search.message)
    const run = nonEmpty(search.run)
    return {
      ...(message === undefined ? {} : { message }),
      ...(run === undefined ? {} : { run }),
      ...(run !== undefined && search.runView === "page"
        ? { runView: "page" as const }
        : {}),
    }
  },
  component: ChatLayoutRoute,
})

function ChatLayoutRoute() {
  const { chatId } = Route.useParams()
  const { message, run, runView } = Route.useSearch()
  return (
    <ChatLayout
      chatId={chatId}
      message={message}
      run={run}
      runPage={runView === "page"}
    />
  )
}
