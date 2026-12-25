import { useQuery } from "@tanstack/react-query"

import { loadProblemText } from "@/api/errors"
import type { Step } from "@/observebase/request-model"

import { ActionRequestCard } from "./action-request-card"
import { runActionRequestsQuery, useActionRequestsLive } from "./queries"

export function RunActionRequests({
  runId,
  steps,
}: {
  runId: string
  steps: readonly Step[]
}) {
  const asked = steps.some(
    (step) => step.tool === "propose_action" && step.status === "ok"
  )
  return asked ? <Requests runId={runId} /> : null
}

function Requests({ runId }: { runId: string }) {
  const query = useQuery(runActionRequestsQuery(runId))
  useActionRequestsLive()
  if (query.data === undefined) {
    return query.isError ? (
      <p className="text-13 text-muted-foreground">
        {loadProblemText(query.error)}
      </p>
    ) : null
  }
  return query.data.action_requests.map((request) => (
    <ActionRequestCard key={request.id} request={request} />
  ))
}
