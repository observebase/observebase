import { useState, type RefObject } from "react"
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

import { serviceProblems, useDeleteService, type Service } from "./queries"

type Props = {
  service: Service
  onClose: () => void
  onDeleted: () => void
  finalFocus: RefObject<HTMLElement | null>
}

export function DeleteServiceDialog({
  service,
  onClose,
  onDeleted,
  finalFocus,
}: Props) {
  const remove = useDeleteService(service.id)
  const [problem, setProblem] = useState<string | null>(null)

  function confirm() {
    setProblem(null)
    remove.mutateAsync().then(
      () => {
        toast.success(`Deleted ${service.name}`)
        onDeleted()
      },
      (error: unknown) => setProblem(problemText(error, serviceProblems))
    )
  }

  return (
    <AlertDialog
      open
      onOpenChange={(open) => {
        if (!open && !remove.isPending) onClose()
      }}
    >
      <AlertDialogContent finalFocus={finalFocus}>
        <AlertDialogHeader>
          <AlertDialogTitle className="wrap-anywhere">
            Delete {service.name}?
          </AlertDialogTitle>
          <AlertDialogDescription>
            Its owner, links and saved calls are deleted for everyone. If the
            service still sends telemetry, it comes back without them.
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
            Delete service
          </AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  )
}
