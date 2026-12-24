import { useRef, useState } from "react"
import { useNavigate } from "@tanstack/react-router"
import { LoaderCircleIcon } from "lucide-react"
import { toast } from "sonner"

import { problemText } from "@/api/errors"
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
import { Button } from "@/components/ui/button"
import {
  hoverableWhenDisabled,
  useDisabledReason,
} from "@/components/ui/disabled-reason"
import { dashboardCountText } from "@/dashboards/folder-groups"

import { useDeleteFolder, type Folder } from "./queries"

export function DeleteFolderCard({ folder }: { folder: Folder }) {
  const navigate = useNavigate()
  const trigger = useRef<HTMLButtonElement>(null)
  const remove = useDeleteFolder(folder.id)
  const [open, setOpen] = useState(false)
  const [problem, setProblem] = useState<string | null>(null)
  const empty = folder.dashboard_count === 0
  const holding = useDisabledReason(
    empty
      ? null
      : `Move or delete the ${dashboardCountText(folder.dashboard_count)} in it first.`
  )

  function changeOpen(next: boolean) {
    if (!next && remove.isPending) return
    setOpen(next)
    if (!next) {
      setProblem(null)
      remove.reset()
    }
  }

  function confirm() {
    setProblem(null)
    remove.mutateAsync().then(
      () => {
        toast.success(`Deleted ${folder.title}`)
        void navigate({ to: "/dashboards" })
      },
      (error: unknown) =>
        setProblem(
          problemText(error, {
            codes: {
              folder_not_empty:
                "This folder still holds dashboards, observations, answers or saved searches. Move or delete them first, and empty them from the trash.",
            },
            notFound: "This folder no longer exists.",
          })
        )
    )
  }

  return (
    <section
      aria-labelledby="delete-folder-heading"
      className="mb-4 flex flex-wrap items-center justify-between gap-x-4 gap-y-2.5 rounded-card border bg-background px-4 py-3.5"
    >
      <h2 id="delete-folder-heading" className="text-sm font-semibold">
        Delete folder
      </h2>
      <span className="sr-only">{holding.hint}</span>
      <Button
        ref={trigger}
        variant="destructive"
        disabled={!empty}
        focusableWhenDisabled
        className={hoverableWhenDisabled}
        {...holding.props}
        onClick={() => setOpen(true)}
      >
        Delete folder
      </Button>
      <AlertDialog open={open} onOpenChange={changeOpen}>
        <AlertDialogContent finalFocus={trigger}>
          <AlertDialogHeader>
            <AlertDialogTitle className="wrap-anywhere">
              Delete {folder.title}?
            </AlertDialogTitle>
          </AlertDialogHeader>
          {problem !== null ? (
            <Alert variant="destructive">
              <AlertDescription>{problem}</AlertDescription>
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
              onClick={confirm}
            >
              {remove.isPending ? (
                <LoaderCircleIcon
                  aria-hidden="true"
                  className="motion-safe:animate-spin"
                />
              ) : null}
              Delete folder
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </section>
  )
}
