import type { ReactNode } from "react"
import { useQuery, useQueryClient } from "@tanstack/react-query"
import { toast } from "sonner"

import { EntryBody } from "@/activity/entry-frame"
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

function useWaitingRequest(run: Run) {
  const request = useQuery({
    ...observebaseRequestQuery(run.id),
    enabled: run.assigned_kind === "builtin",
    retry: false,
  }).data
  useRefreshThreadsWhenEnded(runProgress(request, run.status))
  return request
}

export function RefreshWhenEnded({ run }: { run: Run }) {
  useWaitingRequest(run)
  return null
}

export function WaitingRun({
  run,
  agentName,
  thread,
}: {
  run: Run
  agentName: string
  thread: ReactNode
}) {
  const request = useWaitingRequest(run)
  if (request === undefined || !threadWorking(request)) {
    return <RunLine run={run} agentName={agentName} />
  }
  const customName = request.scope?.custom_agent?.name
  return (
    <div className="flex gap-2.5 pt-3">
      <AuthorMark
        mark={
          customName === undefined
            ? observebaseAgentMark
            : customAgentMark(customName)
        }
        size={24}
      />
      <div className="flex min-w-0 flex-1 flex-col gap-1 pt-0.5">
        <p className="text-13 font-medium">{customName ?? agentName}</p>
        <EntryBody>
          I'm working on this in a thread. The answer comes here when it ends.
        </EntryBody>
        {thread ?? <LiveRun request={request} />}
      </div>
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
              onSettled: () => {
                void queryClient.invalidateQueries({ queryKey: threadKeys.all })
                void queryClient.invalidateQueries({
                  queryKey: observebaseKeys.request(runId),
                })
              },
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
