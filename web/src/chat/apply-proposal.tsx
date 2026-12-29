import { useQuery, useQueryClient } from "@tanstack/react-query"
import { Link } from "@tanstack/react-router"
import { toast } from "sonner"

import { problemText } from "@/api/errors"
import { proposalKeys } from "@/api/keys"
import { applyState } from "@/runs/proposal-model"
import { Button, buttonVariants } from "@/components/ui/button"
import { proposalLink } from "@/lib/links"
import { cn } from "@/lib/utils"
import { useActivitySubscription } from "@/live/activity-stream"
import { mergeProblems } from "@/proposals/merge-problem"
import { proposalQuery, useMergeProposal } from "@/proposals/queries"

const proposalEvents = [
  "proposal.updated",
  "proposal.merged",
  "proposal.discarded",
] as const

export function ApplyProposal({
  proposalId,
  look = "text",
  className,
}: {
  proposalId: string
  look?: "text" | "button"
  className?: string
}) {
  const queryClient = useQueryClient()
  const proposal = useQuery(proposalQuery(proposalId)).data
  const merge = useMergeProposal(proposalId)
  const refresh = () =>
    void queryClient.invalidateQueries({
      queryKey: proposalKeys.detail(proposalId),
    })
  useActivitySubscription({
    types: proposalEvents,
    onEvent: (event) => {
      if (event.target.id === proposalId) refresh()
    },
    onGap: refresh,
  })
  if (proposal === undefined) return null
  const state = applyState(proposal)
  switch (state.kind) {
    case "closed":
      return <span className="text-xs text-muted-foreground">{state.text}</span>
    case "review":
      return (
        <Link
          {...proposalLink(proposalId)}
          className={cn(
            buttonVariants(
              look === "text"
                ? { variant: "ghost", size: "xs" }
                : { variant: "outline", size: "sm" }
            ),
            className
          )}
        >
          Open proposal
        </Link>
      )
    case "apply":
      return (
        <Button
          type="button"
          variant={look === "text" ? "ghost" : "default"}
          size={look === "text" ? "xs" : "sm"}
          className={className}
          disabled={merge.isPending}
          onClick={() =>
            merge.mutate(
              { revision: proposal.revision, choices: [] },
              {
                onSuccess: (merged) =>
                  toast.success(
                    merged.merged_version === null
                      ? "Applied; the dashboard already had this change"
                      : `Applied as version ${merged.merged_version}`
                  ),
                onError: (error) =>
                  toast.error(problemText(error, mergeProblems)),
              }
            )
          }
        >
          {state.label}
        </Button>
      )
  }
}
