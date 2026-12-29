import type { ReactNode } from "react"

import { ApiError, loadProblemText } from "@/api/errors"
import { LoadProblem } from "@/components/load-problem"
import { Skeleton } from "@/components/ui/skeleton"
import { couldNotLoad } from "@/lib/copy"
import {
  useObservebaseRequest,
  type ObservebaseRequest,
} from "@/observebase/queries"

import { RunBody } from "./run-body"
import { runSubline } from "./run-trace-model"

export function useRunBody(
  runId: string,
  unread?: ReactNode
): {
  request: ObservebaseRequest | undefined
  description: string | undefined
  body: ReactNode
} {
  const query = useObservebaseRequest(runId)
  const request = query.data
  if (request !== undefined) {
    return {
      request,
      description: runSubline(request),
      body: <RunBody key={request.id} request={request} />,
    }
  }
  if (query.isError && unread !== undefined) {
    return { request, description: undefined, body: unread }
  }
  const missing = query.error instanceof ApiError && query.error.status === 404
  return {
    request,
    description: undefined,
    body: query.isError ? (
      <LoadProblem
        title={missing ? "Run not found" : couldNotLoad("this run")}
        detail={loadProblemText(query.error)}
        retrying={query.isFetching}
        onRetry={() => void query.refetch()}
      />
    ) : (
      <div aria-busy="true">
        <Skeleton className="h-24 w-full rounded-card" />
      </div>
    ),
  }
}
