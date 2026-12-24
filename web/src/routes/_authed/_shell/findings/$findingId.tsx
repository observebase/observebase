import { useState } from "react"
import {
  Link,
  createFileRoute,
  redirect,
  useRouter,
} from "@tanstack/react-router"

import { ApiError, loadProblemText } from "@/api/errors"
import { LoadProblem } from "@/components/load-problem"
import { buttonVariants } from "@/components/ui/button"
import { answerQuery } from "@/answers/queries"
import { couldNotLoad } from "@/lib/copy"
import { useDocumentTitle } from "@/lib/document-title"
import { observationsLink, runLink } from "@/lib/links"
import { cn } from "@/lib/utils"
import { CannotOpenChat } from "@/observebase/cannot-open-chat"

export const Route = createFileRoute("/_authed/_shell/findings/$findingId")({
  beforeLoad: async ({ params, context }) => {
    const { finding } = await context.queryClient.query(
      answerQuery(params.findingId)
    )
    if (finding.observation_id !== null) {
      throw redirect({
        to: "/o/$observationId",
        params: { observationId: finding.observation_id },
        replace: true,
      })
    }
    if (finding.agent_request_id !== null) {
      throw redirect({ ...runLink(finding.agent_request_id), replace: true })
    }
  },
  component: CannotOpenChat,
  errorComponent: FindingRedirectError,
})

function FindingRedirectError({
  error,
  reset,
}: {
  error: unknown
  reset: () => void
}) {
  const router = useRouter()
  const [retrying, setRetrying] = useState(false)
  const missing = error instanceof ApiError && error.status === 404
  useDocumentTitle(missing ? "Answer not found" : couldNotLoad("the answer"))
  if (missing) {
    return (
      <div className="flex min-h-full flex-col items-center justify-center gap-4 text-center">
        <h1 className="text-2xl font-semibold">Answer not found</h1>
        <p className="text-sm text-muted-foreground">
          This answer does not exist or you cannot see it
        </p>
        <Link
          {...observationsLink()}
          className={cn(buttonVariants({ variant: "outline" }))}
        >
          Back to Observations
        </Link>
      </div>
    )
  }
  return (
    <LoadProblem
      title={couldNotLoad("the answer")}
      detail={loadProblemText(error)}
      retrying={retrying}
      onRetry={() => {
        setRetrying(true)
        reset()
        void router.invalidate().finally(() => setRetrying(false))
      }}
    />
  )
}
