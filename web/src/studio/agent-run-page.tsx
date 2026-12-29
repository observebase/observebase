import { AgentRunRoute } from "@/chat/thread/agent-run-route"
import type { TraceOpening } from "@/chat/thread/thread-view"

import { useAgentObservation } from "./agent-observation-panel"

export function AgentRunPage({
  customAgentId,
  threadId,
  opensAt,
}: {
  customAgentId: string
  threadId: string
  opensAt: TraceOpening | undefined
}) {
  const { toggle, panel } = useAgentObservation(customAgentId)
  return (
    <>
      <AgentRunRoute
        customAgentId={customAgentId}
        threadId={threadId}
        panel={toggle}
        opensAt={opensAt}
      />
      {panel}
    </>
  )
}
