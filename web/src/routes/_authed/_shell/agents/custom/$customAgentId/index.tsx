import { createFileRoute } from "@tanstack/react-router"

import { threadParam } from "@/discussion/thread-param"
import { useDocumentTitle } from "@/lib/document-title"
import { keepAskedRun } from "@/lib/links"
import { requireStudio } from "@/studio/require-studio"
import { CustomAgentPage } from "@/studio/custom-agent-page"

type CustomAgentSearch = {
  thread?: string | undefined
  chat?: string | undefined
  message?: string | undefined
  about?: string | undefined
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
    about: threadParam(search.about),
  }),
  beforeLoad: requireStudio,
  component: CustomAgentRoute,
})

function CustomAgentRoute() {
  useDocumentTitle("Custom agent - Observebase")
  const { customAgentId } = Route.useParams()
  const { thread, chat, message, about } = Route.useSearch()
  const navigate = Route.useNavigate()
  return (
    <CustomAgentPage
      key={customAgentId}
      id={customAgentId}
      threadId={thread}
      threadChatId={chat}
      message={message}
      about={[
        about ?? null,
        (runId) =>
          void navigate({
            search: (now) => ({ ...now, about: runId ?? undefined }),
            replace: true,
          }),
      ]}
      onCloseThread={() => void navigate({ search: keepAskedRun })}
    />
  )
}
