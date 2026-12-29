import { useRef, useState } from "react"
import { useNavigate } from "@tanstack/react-router"
import { LoaderCircleIcon, Trash2Icon } from "lucide-react"
import { toast } from "sonner"

import { problemText } from "@/api/errors"
import { MoreActions } from "@/components/more-actions"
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
import { DropdownMenuItem } from "@/components/ui/dropdown-menu"

import {
  knowledgeProblems,
  useDeleteKnowledge,
  type KnowledgeEntry,
} from "./queries"

export function DeleteKnowledge({ entry }: { entry: KnowledgeEntry }) {
  const navigate = useNavigate()
  const remove = useDeleteKnowledge(entry.id, () => {
    toast.success(`Deleted ${entry.title}`)
    void navigate({ to: "/knowledge", replace: true })
  })
  const menu = useRef<HTMLButtonElement>(null)
  const [open, setOpen] = useState(false)

  function changeOpen(next: boolean) {
    if (!next && remove.isPending) return
    setOpen(next)
    if (!next) remove.reset()
  }

  return (
    <>
      <MoreActions ref={menu}>
        <DropdownMenuItem variant="destructive" onClick={() => setOpen(true)}>
          <Trash2Icon aria-hidden="true" />
          Delete entry
        </DropdownMenuItem>
      </MoreActions>
      <AlertDialog open={open} onOpenChange={changeOpen}>
        <AlertDialogContent finalFocus={menu}>
          <AlertDialogHeader>
            <AlertDialogTitle className="wrap-anywhere">
              Delete {entry.title}?
            </AlertDialogTitle>
            <AlertDialogDescription>
              Agents stop reading it, and the suggestions about it are deleted
              too. This cannot be undone.
            </AlertDialogDescription>
          </AlertDialogHeader>
          {remove.isError ? (
            <Alert variant="destructive">
              <AlertDescription>
                {problemText(remove.error, knowledgeProblems)}
              </AlertDescription>
            </Alert>
          ) : null}
          <AlertDialogFooter>
            <AlertDialogCancel aria-disabled={remove.isPending}>
              Cancel
            </AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              disabled={remove.isPending}
              focusableWhenDisabled
              aria-busy={remove.isPending}
              onClick={() => remove.mutate()}
            >
              {remove.isPending ? (
                <LoaderCircleIcon
                  aria-hidden="true"
                  className="motion-safe:animate-spin"
                />
              ) : null}
              Delete entry
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </>
  )
}
