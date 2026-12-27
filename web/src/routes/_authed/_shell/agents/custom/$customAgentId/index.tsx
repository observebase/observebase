import { createFileRoute } from "@tanstack/react-router"

import { threadParam } from "@/discussion/thread-param"
import { useDocumentTitle } from "@/lib/document-title"
import { requireStudio } from "@/studio/require-studio"
import { CustomAgentPage } from "@/studio/custom-agent-page"

type CustomAgentSearch = {
  thread?: string | undefined
  chat?: string | undefined
  message?: string | undefined
}

export const Route = createFileRoute(
  "/_authed/_shell/agents/custom/$customAgentId/"
)({
  staticData: {
    crumbs: [{ label: "Custom agent" }],
  },
  validateSearch: (search: Record<string, unknown>): CustomAgentSearch => ({
    thread: threadParam(search.thread),
    chat: threadParam(search.chat),
    message: threadParam(search.message),
  }),
  beforeLoad: requireStudio,
  component: CustomAgentRoute,
})

function CustomAgentRoute() {
  useDocumentTitle("Custom agent - Observebase")
  const { customAgentId } = Route.useParams()
  const { thread, chat, message } = Route.useSearch()
  const navigate = Route.useNavigate()
  return (
    <CustomAgentPage
      key={customAgentId}
      id={customAgentId}
      threadId={thread}
      threadChatId={chat}
      message={message}
      onCloseThread={() => void navigate({ search: {} })}
    />
  )
}
