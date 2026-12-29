import { useQuery } from "@tanstack/react-query"

import { ApiError, loadProblemText } from "@/api/errors"
import { rightPanelMin } from "@/components/dock/panel-width"
import { LoadProblem } from "@/components/load-problem"
import { Skeleton } from "@/components/ui/skeleton"
import { couldNotLoad } from "@/lib/copy"
import { AgentDeleted } from "@/studio/agent-deleted"
import { AskAboutRun } from "@/studio/ask-about-run"
import { customAgentQuery, isWholeAgent } from "@/studio/queries"
import { takesQuestions } from "@/studio/state"

import { useTracePanel } from "../run-panel/use-trace-panel"
import { useThreadPlacement } from "./thread-placement"
import type { PanelToggle } from "./thread-menu"
import { ThreadView, type TraceOpening } from "./thread-view"
import { WakeCard } from "./wake-card"

export function AgentRunRoute({
  customAgentId,
  threadId,
  panel,
  opensAt,
}: {
  customAgentId: string
  threadId: string
  panel?: PanelToggle | undefined
  opensAt?: TraceOpening | undefined
}) {
  const { trace } = useThreadPlacement({
    otherPanels: panel?.shown === true ? [rightPanelMin] : [],
    inPlace: true,
  })
  const { openTrace, tracePanel } = useTracePanel(trace, threadId)
  const agent = useQuery(customAgentQuery(customAgentId))
  if (agent.error instanceof ApiError && agent.error.status === 404) {
    return <AgentDeleted kept={false} />
  }
  if (agent.isError && agent.data === undefined) {
    return (
      <LoadProblem
        title={couldNotLoad("this run")}
        detail={loadProblemText(agent.error)}
        retrying={agent.isFetching}
        onRetry={() => void agent.refetch()}
      />
    )
  }
  if (agent.data === undefined) {
    return (
      <div aria-busy="true" className="pt-4">
        <Skeleton className="h-24 w-full rounded-card" />
      </div>
    )
  }
  const whole = isWholeAgent(agent.data) ? agent.data : null
  if (whole === null || whole.chat_id === null) {
    return <p className="pt-4 text-sm">Thread not found</p>
  }
  const deleted = whole.deleted_at !== undefined
  return (
    <>
      {deleted ? <AgentDeleted kept /> : null}
      <ThreadView
        key={threadId}
        chatId={whole.chat_id}
        threadId={threadId}
        placement="centre"
        place={{ kind: "agent", customAgentId, threadId }}
        parentLabel={whole.name}
        panel={panel}
        onOpenTrace={openTrace}
        opensAt={opensAt}
        ask={
          takesQuestions(whole)
            ? (runId) => <AskAboutRun agentId={customAgentId} runId={runId} />
            : undefined
        }
        wake={(request) => (
          <WakeCard agent={whole} threadId={threadId} request={request} />
        )}
      />
      {tracePanel}
    </>
  )
}
