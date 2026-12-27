import { createFileRoute } from "@tanstack/react-router"

import { useDocumentTitle } from "@/lib/document-title"
import { keepAskedRun } from "@/lib/links"
import { AgentRunPage } from "@/studio/agent-run-page"
import { requireStudio } from "@/studio/require-studio"
import { parseRunPageSearch, runPageSearchOf } from "@/studio/run-page-search"

export const Route = createFileRoute(
  "/_authed/_shell/agents/custom/$customAgentId/runs/$threadId"
)({
  staticData: {
    crumbs: [{ label: "Agent Studio", to: "/agents" }],
    pageTitle: true,
  },
  validateSearch: parseRunPageSearch,
  beforeLoad: requireStudio,
  component: AgentRunRouteComponent,
})

function AgentRunRouteComponent() {
  useDocumentTitle("Run - Observebase")
  const { customAgentId, threadId } = Route.useParams()
  const { tab = "thread" } = Route.useSearch()
  const navigate = Route.useNavigate()
  return (
    <AgentRunPage
      customAgentId={customAgentId}
      threadId={threadId}
      tab={tab}
      onTab={(next) =>
        void navigate({
          search: (now) => ({ ...keepAskedRun(now), ...runPageSearchOf(next) }),
          replace: true,
        })
      }
    />
  )
}
