import { AgentRunRoute } from "@/chat/thread/agent-run-route"
import type { ThreadTab } from "@/chat/thread/thread-model"

import { useAgentObservation } from "./agent-observation-panel"

export function AgentRunPage({
  customAgentId,
  threadId,
  tab,
  onTab,
}: {
  customAgentId: string
  threadId: string
  tab: ThreadTab
  onTab: (tab: ThreadTab) => void
}) {
  const { toggle, panel } = useAgentObservation(customAgentId, threadId)
  return (
    <>
      <AgentRunRoute
        customAgentId={customAgentId}
        threadId={threadId}
        panel={toggle}
        tab={tab}
        onTab={onTab}
      />
      {panel}
    </>
  )
}
