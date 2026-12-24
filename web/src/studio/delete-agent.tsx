import { useRef, useState, type RefObject } from "react"
import { useNavigate } from "@tanstack/react-router"
import { EllipsisIcon } from "lucide-react"
import { toast } from "sonner"

import { problemText } from "@/api/errors"
import { Alert, AlertDescription } from "@/components/ui/alert"
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog"
import { Button } from "@/components/ui/button"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu"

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
      <AlertDialogContent finalFocus={returnFocus}>
        <AlertDialogHeader>
          <AlertDialogTitle className="wrap-anywhere">
            Delete {agent.name}?
          </AlertDialogTitle>
          <AlertDialogDescription>
            The agent stops and leaves the list. Its runs, cost and audit events
            are kept, and its chat threads and replies stay, read only and
            marked deleted.
          </AlertDialogDescription>
        </AlertDialogHeader>
        {problem === null ? null : (
          <Alert variant="destructive">
            <AlertDescription>{problem}</AlertDescription>
          </Alert>
        )}
        <AlertDialogFooter>
          <AlertDialogCancel aria-disabled={remove.isPending}>
            Cancel
          </AlertDialogCancel>
          <AlertDialogAction
            variant="destructive"
            disabled={remove.isPending}
            focusableWhenDisabled
            aria-busy={remove.isPending}
            onClick={confirm}
          >
            Delete agent
          </AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  )
}

export function DeleteAgentMenu({
  agent,
  size = "icon",
}: {
  agent: Pick<CustomAgent, "id" | "name">
  size?: "icon" | "icon-sm"
}) {
  const navigate = useNavigate()
  const trigger = useRef<HTMLButtonElement>(null)
  const [deleting, setDeleting] = useState(false)
  return (
    <>
      <DropdownMenu>
        <DropdownMenuTrigger
          render={
            <Button
              ref={trigger}
              variant="ghost"
              size={size}
              aria-label="More"
              title="More"
            />
          }
        >
          <EllipsisIcon aria-hidden="true" />
        </DropdownMenuTrigger>
        <DropdownMenuContent align="end" className="w-40">
          <DropdownMenuItem
            variant="destructive"
            onClick={() => setDeleting(true)}
          >
            Delete agent
          </DropdownMenuItem>
        </DropdownMenuContent>
      </DropdownMenu>
      <DeleteAgentDialog
        agent={agent}
        open={deleting}
        onOpenChange={setDeleting}
        returnFocus={trigger}
        onDeleted={() => void navigate({ to: "/agents" })}
      />
    </>
  )
}
