import { useState } from "react"
import { createFileRoute, redirect, useRouter } from "@tanstack/react-router"

import { ApiError, loadProblemText } from "@/api/errors"
import { RunAlone } from "@/chat/run-alone"
import { resolveRunPlace } from "@/chat/run-thread"
import { LoadProblem } from "@/components/load-problem"
import { couldNotLoad } from "@/lib/copy"
import { useDocumentTitle } from "@/lib/document-title"
import { agentRunLink, chatLink, chatThreadLink } from "@/lib/links"
import { CannotOpenChat } from "@/observebase/cannot-open-chat"

export const Route = createFileRoute("/_authed/_shell/_chat/c/$requestId")({
  staticData: { crumbs: [{ label: "Chats", to: "/chats" }, { label: "Run" }] },
  beforeLoad: async ({ params, context }) => {
    const place = await resolveRunPlace(context.queryClient, params.requestId)
    switch (place.kind) {
      case "thread":
        throw redirect({
          ...chatThreadLink(place.chatId, place.threadId),
          replace: true,
        })
      case "message":
        throw redirect({
          ...chatLink(place.chatId),
          search: { message: place.messageId },
          replace: true,
        })
      case "chat":
        throw redirect({ ...chatLink(place.chatId), replace: true })
      case "agent":
        throw redirect({
          ...agentRunLink(place.customAgentId, place.threadId),
          replace: true,
        })
      case "none":
        return
    }
  },
  component: RunWithoutChat,
  errorComponent: RunRedirectError,
})

function RunWithoutChat() {
  const { requestId } = Route.useParams()
  return <RunAlone requestId={requestId} />
}

function RunRedirectError({
  error,
  reset,
}: {
  error: unknown
  reset: () => void
}) {
  if (error instanceof ApiError && error.status === 404) {
    return <CannotOpenChat />
  }
  return <ChatLoadProblem error={error} reset={reset} />
}

function ChatLoadProblem({
  error,
  reset,
}: {
  error: unknown
  reset: () => void
}) {
  const router = useRouter()
  const [retrying, setRetrying] = useState(false)
  useDocumentTitle(couldNotLoad("the chat"))
  return (
    <LoadProblem
      title={couldNotLoad("the chat")}
      detail={loadProblemText(error)}
      retrying={retrying}
      onRetry={() => {
        setRetrying(true)
        reset()
        void router.invalidate().finally(() => setRetrying(false))
      }}
    />
  )
}
