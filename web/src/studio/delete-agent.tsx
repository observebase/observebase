import { useState, type RefObject } from "react"
import { toast } from "sonner"

import { problemText } from "@/api/errors"
import { DeleteDialogContent } from "@/components/delete-dialog-content"
import { AlertDialog } from "@/components/ui/alert-dialog"

import {
  customAgentProblems,
  useDeleteCustomAgent,
  type CustomAgent,
} from "./queries"

export function DeleteAgentDialog({
  agent,
  open,
  onOpenChange,
  returnFocus,
  onDeleted,
}: {
  agent: Pick<CustomAgent, "id" | "name">
  open: boolean
  onOpenChange: (open: boolean) => void
  returnFocus: RefObject<HTMLButtonElement | null>
  onDeleted?: () => void
}) {
  const remove = useDeleteCustomAgent()
  const [problem, setProblem] = useState<string | null>(null)

  function changeOpen(next: boolean) {
    if (!next && remove.isPending) return
    onOpenChange(next)
    if (!next) {
      setProblem(null)
      remove.reset()
    }
  }

  function confirm() {
    setProblem(null)
    remove.mutateAsync(agent.id).then(
      () => {
        toast.success(`Deleted ${agent.name}`)
        onOpenChange(false)
        onDeleted?.()
      },
      (error: unknown) => setProblem(problemText(error, customAgentProblems))
    )
  }

  return (
    <AlertDialog open={open} onOpenChange={changeOpen}>
      <DeleteDialogContent
        name={agent.name}
        actionLabel="Delete agent"
        problem={problem}
        isDeleting={remove.isPending}
        finalFocus={returnFocus}
        onConfirm={confirm}
      >
        The agent stops and leaves the list. Its runs, cost and audit events are
        kept, and its chat threads and replies stay, read only and marked
        deleted.
      </DeleteDialogContent>
    </AlertDialog>
  )
}
