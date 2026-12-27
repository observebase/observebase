import type { ReactNode } from "react"
import { useQuery } from "@tanstack/react-query"
import { Link } from "@tanstack/react-router"

import { ApiError, loadProblemText } from "@/api/errors"
import { EmptyState } from "@/components/empty-state"
import { LoadProblem } from "@/components/load-problem"
import { PageHeader } from "@/components/page-header"
import { buttonVariants } from "@/components/ui/button"
import { Skeleton } from "@/components/ui/skeleton"
import { couldNotLoad } from "@/lib/copy"
import { cn } from "@/lib/utils"

import {
  customAgentQuery,
  isWholeAgent,
  type CustomAgent,
  type CustomAgentSummary,
} from "./queries"

function NotFound() {
  return (
    <>
      <PageHeader title="Custom agent not found" />
      <EmptyState
        title="This custom agent does not exist or is not yours to see."
        action={
          <Link
            to="/agents"
            className={cn(buttonVariants({ variant: "outline", size: "sm" }))}
          >
            Back to Agent Studio
          </Link>
        }
      />
    </>
  )
}

export function CustomAgentGate({
  id,
  summary,
  children,
}: {
  id: string
  summary?: (agent: CustomAgentSummary) => ReactNode
  children: (agent: CustomAgent) => ReactNode
}) {
  const query = useQuery(customAgentQuery(id))
  const agent = query.data
  if (agent !== undefined) {
    if (isWholeAgent(agent)) return children(agent)
    return summary === undefined ? <NotFound /> : summary(agent)
  }
  if (query.error instanceof ApiError && query.error.status === 404) {
    return <NotFound />
  }
  if (query.isError) {
    return (
      <LoadProblem
        title={couldNotLoad("this custom agent")}
        detail={loadProblemText(query.error)}
        retrying={query.isFetching}
        onRetry={() => void query.refetch()}
      />
    )
  }
  return <Skeleton aria-busy="true" className="h-40 rounded-card" />
}
