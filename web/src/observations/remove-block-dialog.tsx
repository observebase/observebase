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

type Props = {
  title: string
  count?: number
  open: boolean
  onOpenChange: (open: boolean) => void
  onConfirm: () => void
}

export function RemoveBlockDialog({
  title,
  count = 1,
  open,
  onOpenChange,
  onConfirm,
}: Props) {
  return (
    <AlertDialog open={open} onOpenChange={onOpenChange}>
      <AlertDialogContent>
        <AlertDialogHeader>
          <AlertDialogTitle>
            {count === 1 ? "Delete this block?" : `Delete ${count} blocks?`}
          </AlertDialogTitle>
          <AlertDialogDescription>
            {count === 1
              ? `"${title}" was written by an agent. Deleting it removes its text and citations for everyone.`
              : `An agent wrote ${count} of these blocks. Deleting them removes their text and citations for everyone.`}{" "}
            You can bring it back from Version history.
          </AlertDialogDescription>
        </AlertDialogHeader>
        <AlertDialogFooter>
          <AlertDialogCancel>Cancel</AlertDialogCancel>
          <AlertDialogAction variant="destructive" onClick={onConfirm}>
            {count === 1 ? "Delete block" : "Delete blocks"}
          </AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  )
}
