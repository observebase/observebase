import { InfoIcon } from "lucide-react"
import { toast } from "sonner"

import { problemText } from "@/api/errors"
import { Button } from "@/components/ui/button"
import { useCancelRequest } from "@/observebase/queries"

import {
  savedWithoutRunText,
  waitingText,
  type DeliveryOutcome,
} from "./responder"

function CancelRun({
  runId,
  onCancelled,
}: {
  runId: string
  onCancelled: () => void
}) {
  const cancel = useCancelRequest(runId)
  return (
    <Button
      type="button"
      variant="outline"
      size="xs"
      disabled={cancel.isPending}
      aria-busy={cancel.isPending}
      onClick={() =>
        cancel.mutate(undefined, {
          onSuccess: onCancelled,
          onError: (error) =>
            toast.error(
              problemText(error, { fallback: "The run could not be canceled." })
            ),
        })
      }
    >
      Cancel
    </Button>
  )
}

export function DeliveryNote({
  outcome,
  onCancelled,
}: {
  outcome: DeliveryOutcome
  onCancelled: () => void
}) {
  if (outcome.delivery === "no_run") {
    return (
      <p
        role="status"
        className="flex items-center gap-2 rounded-card bg-muted px-3 py-2 text-13"
      >
        <InfoIcon
          aria-hidden="true"
          className="size-3.5 flex-none text-muted-foreground"
        />
        {savedWithoutRunText}
      </p>
    )
  }
  return (
    <div
      role="status"
      className="flex items-center gap-2 text-xs text-muted-foreground"
    >
      <span
        aria-hidden="true"
        className="size-1.5 flex-none rounded-full bg-primary"
      />
      <span>{waitingText(outcome.agentName)}</span>
      {outcome.runId === null ? null : (
        <CancelRun runId={outcome.runId} onCancelled={onCancelled} />
      )}
    </div>
  )
}
