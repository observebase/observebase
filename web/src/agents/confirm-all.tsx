import { useRef, useState, type ReactNode } from "react"
import type { UseMutationResult } from "@tanstack/react-query"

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
import { customAgentProblems } from "@/studio/queries"

export function agentCountText(count: number): string {
  return count === 1 ? "1 custom agent" : `${count} custom agents`
}

export function ConfirmAll({
  mutation,
  trigger,
  variant,
  size,
  className,
  title,
  description,
  action,
}: {
  mutation: UseMutationResult<unknown, Error, void>
  trigger: ReactNode
  variant: "ghost" | "outline"
  size?: "sm"
  className?: string
  title: string
  description: string
  action: string
}) {
  const triggerRef = useRef<HTMLButtonElement>(null)
  const [open, setOpen] = useState(false)
  const [problem, setProblem] = useState<string | null>(null)

  function changeOpen(next: boolean) {
    if (!next && mutation.isPending) return
    setOpen(next)
    if (!next) setProblem(null)
  }

  function confirm() {
    setProblem(null)
    mutation.mutateAsync().then(
      () => setOpen(false),
      (error: unknown) => setProblem(problemText(error, customAgentProblems))
    )
  }

  return (
    <>
      <Button
        ref={triggerRef}
        variant={variant}
        size={size}
        className={className}
        disabled={mutation.isPending}
        onClick={() => setOpen(true)}
      >
        {trigger}
      </Button>
      <AlertDialog open={open} onOpenChange={changeOpen}>
        <AlertDialogContent finalFocus={triggerRef}>
          <AlertDialogHeader>
            <AlertDialogTitle>{title}</AlertDialogTitle>
            <AlertDialogDescription>{description}</AlertDialogDescription>
          </AlertDialogHeader>
          {problem === null ? null : (
            <Alert variant="destructive">
              <AlertDescription>{problem}</AlertDescription>
            </Alert>
          )}
          <AlertDialogFooter>
            <AlertDialogCancel aria-disabled={mutation.isPending}>
              Cancel
            </AlertDialogCancel>
            <AlertDialogAction
              disabled={mutation.isPending}
              focusableWhenDisabled
              aria-busy={mutation.isPending}
              onClick={confirm}
            >
              {action}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </>
  )
}
