import { useQuery } from "@tanstack/react-query"
import { Link } from "@tanstack/react-router"

import { ApiError, loadProblemText } from "@/api/errors"
import { EmptyState } from "@/components/empty-state"
import { LoadProblem } from "@/components/load-problem"
import { buttonVariants } from "@/components/ui/button"
import { Skeleton } from "@/components/ui/skeleton"
import { couldNotLoad } from "@/lib/copy"
import { cn } from "@/lib/utils"

import { ActionRequestCard } from "./action-request-card"
import { actionRequestQuery, useActionRequestsLive } from "./queries"

export function ActionRequestPage({ requestId }: { requestId: string }) {
  const query = useQuery(actionRequestQuery(requestId))
  useActionRequestsLive()
  if (query.error instanceof ApiError && query.error.status === 404) {
    return (
      <EmptyState
        framed
        title="Action request not found"
        action={
          <Link
            to="/action-requests"
            className={cn(buttonVariants({ variant: "outline" }))}
          >
            All action requests
          </Link>
        }
      >
        This request does not exist or you cannot see it.
      </EmptyState>
    )
  }
  if (query.data !== undefined) {
    return <ActionRequestCard request={query.data} />
  }
  if (query.isError) {
    return (
      <LoadProblem
        title={couldNotLoad("this action request")}
        detail={loadProblemText(query.error)}
        retrying={query.isFetching}
        onRetry={() => void query.refetch()}
      />
    )
  }
  return <Skeleton aria-busy="true" className="h-64 rounded-card" />
}
