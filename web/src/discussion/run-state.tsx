import { useQuery, useQueryClient } from "@tanstack/react-query"
import { toast } from "sonner"

import { observebaseKeys, threadKeys } from "@/api/keys"
import { LiveRun } from "@/chat/run-line"
import { threadWorking } from "@/chat/thread/thread-model"
import { RetryButton } from "@/chat/turn-failure"
import { AuthorMark } from "@/components/author-mark"
import {
  RunLine,
  RunLink,
  useRefreshThreadsWhenEnded,
} from "@/conversation/run-answer"
import { runProgress, type Run } from "@/conversation/thread-state"
import { customAgentMark, observebaseAgentMark } from "@/lib/author"
import {
  describeSubmitError,
  observebaseRequestQuery,
  useRetryRequest,
} from "@/observebase/queries"

export function WaitingRun({
  run,
  agentName,
}: {
  run: Run
  agentName: string
}) {
  const request = useQuery({
    ...observebaseRequestQuery(run.id),
    enabled: run.assigned_kind === "builtin",
    retry: false,
  }).data
  useRefreshThreadsWhenEnded(runProgress(request, run.status))
  if (request === undefined || !threadWorking(request)) {
    return <RunLine run={run} agentName={agentName} />
  }
  const customName = request.scope?.custom_agent?.name
  return (
    <div className="flex flex-col gap-0.5">
      <p className="flex items-center gap-1.5 text-13 font-medium">
        <AuthorMark
          mark={
            customName === undefined
              ? observebaseAgentMark
              : customAgentMark(customName)
          }
          size={20}
        />
        {customName ?? agentName}
      </p>
      <LiveRun request={request} />
      <RunLink
        runId={run.id}
        className="self-start text-xs text-muted-foreground"
      />
    </div>
  )
}

export function FailedRun({ runId }: { runId: string }) {
  const queryClient = useQueryClient()
  const request = useQuery({
    ...observebaseRequestQuery(runId),
    retry: false,
  }).data
  const retry = useRetryRequest(runId)
  if (request?.status !== "failed") return null
  return (
    <div className="flex flex-wrap items-center gap-2 text-xs text-muted-foreground">
      {request.allowed_actions.includes("retry") ? (
        <RetryButton
          busy={retry.isPending}
          onClick={() =>
            retry.mutate(undefined, {
              onError: (cause) =>
                toast.error(describeSubmitError(cause).message),
              onSettled: () =>
                Promise.all([
                  queryClient.invalidateQueries({ queryKey: threadKeys.all }),
                  queryClient.invalidateQueries({
                    queryKey: observebaseKeys.request(runId),
                  }),
                ]),
            })
          }
        >
          Retry
        </RetryButton>
      ) : null}
      <RunLink runId={runId} />
    </div>
  )
}
