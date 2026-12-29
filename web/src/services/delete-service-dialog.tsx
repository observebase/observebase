import { useState, type RefObject } from "react"
import { toast } from "sonner"

import { problemText } from "@/api/errors"
import { DeleteDialogContent } from "@/components/delete-dialog-content"
import { AlertDialog } from "@/components/ui/alert-dialog"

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
      <DeleteDialogContent
        name={service.name}
        actionLabel="Delete service"
        problem={problem}
        isDeleting={remove.isPending}
        finalFocus={finalFocus}
        onConfirm={confirm}
      >
        Its owner, links and saved calls are deleted for everyone. If the
        service still sends telemetry, it comes back without them.
      </DeleteDialogContent>
    </AlertDialog>
  )
}
