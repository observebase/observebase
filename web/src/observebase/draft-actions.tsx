import { useState } from "react"
import { toast } from "sonner"

import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog"
import { Button } from "@/components/ui/button"

import { useSaveBuild } from "./build"
import {
  discardDraftErrorText,
  saveDraftErrorText,
  savedDraftText,
  useDiscardDraft,
} from "./draft"

export function DraftActions({
  runId,
  saveLabel,
  discards,
  titles,
  size,
}: {
  runId: string
  saveLabel: string | null
  discards: boolean
  titles: ReadonlyMap<string, string>
  size: "xs" | "sm"
}) {
  const save = useSaveBuild(runId)
  const discard = useDiscardDraft(runId)
  const [confirming, setConfirming] = useState(false)
  const pending = save.isPending || discard.isPending
  const problem =
    save.error !== null
      ? saveDraftErrorText(save.error, titles)
      : discard.error !== null
        ? discardDraftErrorText(discard.error)
        : null
  if (saveLabel === null && !discards) return null
  return (
    <>
      <div className="flex flex-wrap items-center gap-1.5">
        {saveLabel === null ? null : (
          <Button
            type="button"
            size={size}
            disabled={pending}
            onClick={() => {
              discard.reset()
              save.mutate(undefined, {
                onSuccess: (saved) => toast.success(savedDraftText(saved)),
              })
            }}
          >
            {saveLabel}
          </Button>
        )}
        {discards ? (
          <Button
            type="button"
            variant="outline"
            size={size}
            disabled={pending}
            onClick={() => setConfirming(true)}
          >
            Discard
          </Button>
        ) : null}
      </div>
      {problem === null ? null : (
        <p role="alert" className="basis-full text-13 text-destructive">
          {problem}
        </p>
      )}
      <AlertDialog open={confirming} onOpenChange={setConfirming}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>Discard these changes?</AlertDialogTitle>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>Keep</AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              onClick={() => {
                setConfirming(false)
                save.reset()
                discard.mutate(undefined, {
                  onSuccess: () => toast.success("Changes discarded"),
                })
              }}
            >
              Discard
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </>
  )
}
