import { LoaderCircleIcon } from "lucide-react"
import { toast } from "sonner"

import { Alert, AlertDescription } from "@/components/ui/alert"
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog"

import { eventTypeLabel } from "./event-types"
import {
  useDeleteWebhook,
  useRotateSecret,
  useSkipWebhookEvent,
  useUpdateWebhook,
  type Webhook,
} from "./queries"
import { webhookProblemText } from "./webhook-problems"

export type Confirming = {
  kind: "rotate" | "delete" | "skip" | "own"
  webhook: Webhook
}

const confirmTitles: Record<Confirming["kind"], string> = {
  rotate: "Rotate the secret of",
  skip: "Skip the stuck event of",
  own: "Make yourself the owner of",
  delete: "Delete",
}

const confirmActions: Record<Confirming["kind"], string> = {
  rotate: "Rotate secret",
  skip: "Skip event",
  own: "Make me the owner",
  delete: "Delete webhook",
}

export function WebhookConfirm({
  confirming,
  onClose,
  onSecret,
}: {
  confirming: Confirming | null
  onClose: () => void
  onSecret: (webhookName: string, secret: string) => void
}) {
  const rotate = useRotateSecret()
  const remove = useDeleteWebhook()
  const skip = useSkipWebhookEvent()
  const takeOwnership = useUpdateWebhook()
  const busy =
    rotate.isPending ||
    remove.isPending ||
    skip.isPending ||
    takeOwnership.isPending
  const failed = {
    rotate,
    skip,
    own: takeOwnership,
    delete: remove,
  }[confirming?.kind ?? "delete"]

  function change(open: boolean) {
    if (open || busy) return
    onClose()
    rotate.reset()
    remove.reset()
    skip.reset()
    takeOwnership.reset()
  }

  function confirm() {
    if (confirming === null) return
    const { kind, webhook } = confirming
    if (kind === "rotate") {
      rotate.mutate(webhook.id, {
        onSuccess: (rotated) => {
          onClose()
          onSecret(rotated.webhook.name, rotated.secret)
        },
      })
      return
    }
    if (kind === "own") {
      takeOwnership.mutate(
        { id: webhook.id, body: { owner: "me" } },
        {
          onSuccess: () => {
            onClose()
            toast.success(`You now own ${webhook.name}`)
          },
        }
      )
      return
    }
    if (kind === "skip") {
      skip.mutate(webhook.id, {
        onSuccess: ({ skipped }) => {
          onClose()
          toast.success(
            `Skipped ${eventTypeLabel(skipped.event_type)} on ${webhook.name}`
          )
        },
      })
      return
    }
    remove.mutateAsync(webhook.id).then(
      () => {
        onClose()
        toast.success(`Deleted ${webhook.name}`)
      },
      () => {}
    )
  }

  return (
    <AlertDialog open={confirming !== null} onOpenChange={change}>
      <AlertDialogContent>
        <AlertDialogHeader>
          <AlertDialogTitle className="wrap-anywhere">
            {confirmTitles[confirming?.kind ?? "delete"]}{" "}
            {confirming?.webhook.name}?
          </AlertDialogTitle>
        </AlertDialogHeader>
        {failed.isError ? (
          <Alert variant="destructive">
            <AlertDescription>
              {webhookProblemText(failed.error)}
            </AlertDescription>
          </Alert>
        ) : null}
        <AlertDialogFooter>
          <AlertDialogCancel aria-disabled={busy}>Cancel</AlertDialogCancel>
          <AlertDialogAction
            variant={confirming?.kind === "delete" ? "destructive" : "default"}
            disabled={busy}
            focusableWhenDisabled
            aria-busy={busy}
            onClick={confirm}
          >
            {busy ? (
              <LoaderCircleIcon
                aria-hidden="true"
                className="motion-safe:animate-spin"
              />
            ) : null}
            {confirmActions[confirming?.kind ?? "delete"]}
          </AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  )
}
